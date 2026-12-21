package services

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/moby/swarmkit/v2/manager/constraint"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// NonRestartingTaskFailure finds a failed or rejected current-generation replica that cannot
// be replaced under an explicit restart_policy.condition=none. Pending/running
// replacements and failures outside the desired slots never establish failure.
func NonRestartingTaskFailure(
	spec dockerswarm.ServiceSpec, tasks []swarm.ServiceTask, since time.Time,
) (swarm.ServiceTask, bool) {
	if spec.Mode.Replicated == nil || spec.TaskTemplate.RestartPolicy == nil ||
		spec.TaskTemplate.RestartPolicy.Condition != dockerswarm.RestartPolicyConditionNone {
		return swarm.ServiceTask{}, false
	}
	replicas := uint64(1)
	if spec.Mode.Replicated.Replicas != nil {
		replicas = *spec.Mode.Replicated.Replicas
	}
	latest := make(map[int]swarm.ServiceTask)
	for _, task := range tasks {
		if task.Slot <= 0 || task.CreatedAt.Before(since) {
			continue
		}
		if uint64(task.Slot) > replicas {
			continue
		}
		previous, exists := latest[task.Slot]
		if !exists || task.CreatedAt.After(previous.CreatedAt) {
			latest[task.Slot] = task
		}
	}
	var failed swarm.ServiceTask
	for _, task := range latest {
		terminalFailure := task.CurrentState == swarm.TaskStateRejected ||
			(task.CurrentState == swarm.TaskStateFailed && (task.ExitCode == nil || *task.ExitCode != 0))
		if terminalFailure && (failed.ID == "" || task.UpdatedAt.After(failed.UpdatedAt)) {
			failed = task
		}
	}
	return failed, failed.ID != ""
}

// TerminalServiceTaskFailure finds an unreplaced terminal task failure for
// which Swarm has exhausted a finite restart policy or restarts are disabled.
func TerminalServiceTaskFailure(
	spec dockerswarm.ServiceSpec, tasks []swarm.ServiceTask, since time.Time,
) (swarm.ServiceTask, bool) {
	policy := spec.TaskTemplate.RestartPolicy
	if policy == nil || (spec.Mode.Replicated == nil && spec.Mode.Global == nil) {
		return swarm.ServiceTask{}, false
	}
	if policy.Condition != dockerswarm.RestartPolicyConditionNone &&
		(policy.MaxAttempts == nil || *policy.MaxAttempts == 0) {
		return swarm.ServiceTask{}, false
	}
	var failed swarm.ServiceTask
	for _, history := range serviceTaskHistories(spec, tasks, since) {
		task, exhausted := terminalExhaustedTask(history, policy)
		if exhausted && (failed.ID == "" || task.UpdatedAt.After(failed.UpdatedAt)) {
			failed = task
		}
	}
	return failed, failed.ID != ""
}

// ServiceTaskObservation summarizes one desired replica slot or eligible global node.
type ServiceTaskObservation struct {
	// Latest is the current task used for unreplaced failure diagnostics.
	Latest swarm.ServiceTask
	// LastFailure is the newest failed, rejected, or orphaned task by creation time.
	LastFailure swarm.ServiceTask
	// LastStarted is the newest task observed running or complete by creation time.
	LastStarted swarm.ServiceTask
}

// UnreplacedServiceTaskFailures returns current failed tasks, newest failure first.
func UnreplacedServiceTaskFailures(observations map[string]ServiceTaskObservation) []swarm.ServiceTask {
	var failed []swarm.ServiceTask
	for _, observation := range observations {
		if taskFailedToStart(observation.Latest) {
			failed = append(failed, observation.Latest)
		}
	}
	sort.Slice(failed, func(i, j int) bool {
		if failed[i].UpdatedAt.Equal(failed[j].UpdatedAt) {
			return failed[i].ID < failed[j].ID
		}
		return failed[i].UpdatedAt.After(failed[j].UpdatedAt)
	})
	return failed
}

// ObserveServiceTasks shares one grouping between startup and pending-failure diagnostics.
func ObserveServiceTasks(
	spec dockerswarm.ServiceSpec, tasks []swarm.ServiceTask, since time.Time,
) map[string]ServiceTaskObservation {
	observations := make(map[string]ServiceTaskObservation)
	for instance, history := range serviceTaskHistories(spec, tasks, since) {
		observation := ServiceTaskObservation{Latest: latestServiceTask(history)}
		for _, task := range history {
			switch {
			case taskFailedToStart(task):
				if observation.LastFailure.ID == "" || task.CreatedAt.After(observation.LastFailure.CreatedAt) {
					observation.LastFailure = task
				}
			case task.CurrentState == swarm.TaskStateRunning || task.CurrentState == swarm.TaskStateComplete:
				if observation.LastStarted.ID == "" || task.CreatedAt.After(observation.LastStarted.CreatedAt) {
					observation.LastStarted = task
				}
			}
		}
		observations[instance] = observation
	}
	if spec.Mode.Global != nil {
		observeGlobalStartupProgress(observations, spec.TaskTemplate, tasks, since)
	}
	return observations
}

func observeGlobalStartupProgress(
	observations map[string]ServiceTaskObservation, template dockerswarm.TaskSpec,
	tasks []swarm.ServiceTask, since time.Time,
) {
	for _, task := range tasks {
		if task.Node == "" || task.CreatedAt.Before(since) ||
			(task.CurrentState != swarm.TaskStateRunning && task.CurrentState != swarm.TaskStateComplete) ||
			!task.Spec.CompareServiceTemplate(template).Equal() {
			continue
		}
		// A running task proves progress even after rejected history (and
		// the accompanying node metadata) disappears from the snapshot.
		// It does not make the node eligible for counting failures.
		observation := observations[task.Node]
		if observation.LastStarted.ID == "" || task.CreatedAt.After(observation.LastStarted.CreatedAt) {
			observation.LastStarted = task
			observations[task.Node] = observation
		}
	}
}

func taskFailedToStart(task swarm.ServiceTask) bool {
	return task.CurrentState == swarm.TaskStateFailed || task.CurrentState == swarm.TaskStateRejected ||
		task.CurrentState == swarm.TaskStateOrphaned
}

// SwarmKit keys replicated restart history by slot and global history by node.
func serviceTaskHistories(
	spec dockerswarm.ServiceSpec, tasks []swarm.ServiceTask, since time.Time,
) map[string][]swarm.ServiceTask {
	byInstance := make(map[string][]swarm.ServiceTask)
	desiredNodes := globalServiceTaskNodes(spec, tasks)
	replicas := uint64(1)
	if spec.Mode.Replicated != nil && spec.Mode.Replicated.Replicas != nil {
		replicas = *spec.Mode.Replicated.Replicas
	}
	for _, task := range tasks {
		if task.CreatedAt.Before(since) || !task.Spec.CompareServiceTemplate(spec.TaskTemplate).Equal() {
			continue
		}
		key := task.Node
		if spec.Mode.Replicated != nil {
			if task.Slot <= 0 || uint64(task.Slot) > replicas {
				continue
			}
			key = strconv.Itoa(task.Slot)
		} else if key == "" || !desiredNodes[key] {
			continue
		}
		// Keep shutdown attempts on relevant nodes so restart limits include history.
		byInstance[key] = append(byInstance[key], task)
	}
	return byInstance
}

func globalServiceTaskNodes(spec dockerswarm.ServiceSpec, tasks []swarm.ServiceTask) map[string]bool {
	if spec.Mode.Global == nil {
		return nil
	}
	var constraints []constraint.Constraint
	if spec.TaskTemplate.Placement != nil {
		parsed, err := constraint.Parse(spec.TaskTemplate.Placement.Constraints)
		if err != nil {
			return nil
		}
		constraints = parsed
	}
	desired := make(map[string]bool)
	for _, task := range tasks {
		node := task.NodeInfo
		if node == nil {
			if globalTaskEligibleWithoutNodeInfo(task, constraints) {
				desired[task.Node] = true
			}
			continue
		}
		if node.Availability == string(dockerswarm.NodeAvailabilityDrain) ||
			node.Status == string(dockerswarm.NodeStateDown) {
			continue
		}
		// Swarm also shuts down exhausted tasks on eligible nodes. Check current
		// node attributes against the service constraints before keeping their history.
		if (task.DesiredState == swarm.TaskStateRunning ||
			node.Availability == string(dockerswarm.NodeAvailabilityActive) ||
			node.Availability == string(dockerswarm.NodeAvailabilityPause)) &&
			constraint.NodeMatches(constraints, node.ConstraintNode()) {
			desired[task.Node] = true
		}
	}
	return desired
}

func globalTaskEligibleWithoutNodeInfo(task swarm.ServiceTask, constraints []constraint.Constraint) bool {
	return !task.NodeInfoKnown && task.DesiredState == swarm.TaskStateRunning && len(constraints) == 0
}

func terminalExhaustedTask(
	history []swarm.ServiceTask, policy *dockerswarm.RestartPolicy,
) (swarm.ServiceTask, bool) {
	latest := latestServiceTask(history)
	if !terminalServiceTask(latest) {
		return swarm.ServiceTask{}, false
	}
	first := history[0]
	for _, task := range history[1:] {
		if task.CreatedAt.Before(first.CreatedAt) {
			first = task
		}
	}
	if policy.Condition != dockerswarm.RestartPolicyConditionNone &&
		!retryLimitExhausted(history, first.ID, latest.UpdatedAt, policy) {
		return swarm.ServiceTask{}, false
	}
	return latest, true
}

func latestServiceTask(history []swarm.ServiceTask) swarm.ServiceTask {
	latest := history[0]
	for _, task := range history[1:] {
		if task.CreatedAt.After(latest.CreatedAt) ||
			(task.CreatedAt.Equal(latest.CreatedAt) && !terminalServiceTask(task)) {
			latest = task
		}
	}
	return latest
}

func retryLimitExhausted(
	history []swarm.ServiceTask, firstID string, lastFailure time.Time, policy *dockerswarm.RestartPolicy,
) bool {
	var restarts uint64
	for _, task := range history {
		if task.ID == firstID {
			continue
		}
		if policy.Window != nil && *policy.Window > 0 &&
			(!task.CreatedAt.After(lastFailure.Add(-*policy.Window)) || !task.CreatedAt.Before(lastFailure)) {
			continue
		}
		restarts++
	}
	return restarts >= *policy.MaxAttempts
}

func terminalServiceTask(task swarm.ServiceTask) bool {
	return task.CurrentState == swarm.TaskStateRejected ||
		(task.CurrentState == swarm.TaskStateFailed && (task.ExitCode == nil || *task.ExitCode != 0))
}

func (a *Applier) retryRequired(ctx context.Context, service dockerswarm.Service, enabled bool) (bool, error) {
	if !enabled {
		return false, nil
	}
	job := service.Spec.Mode.ReplicatedJob != nil || service.Spec.Mode.GlobalJob != nil
	if !job && failedUpdate(service) {
		return true, nil
	}
	policy := service.Spec.TaskTemplate.RestartPolicy
	if (!job && service.UpdateStatus != nil && service.UpdateStatus.State != dockerswarm.UpdateStateCompleted) ||
		(job && service.JobStatus == nil) || policy == nil {
		return false, nil
	}
	if !job && policy.Condition != dockerswarm.RestartPolicyConditionNone &&
		(policy.MaxAttempts == nil || *policy.MaxAttempts == 0) {
		return false, nil
	}
	tasks, err := a.manager.ListTasks(ctx, service.ID)
	if err != nil {
		return false, fmt.Errorf("inspect service %s retry tasks: %w", service.Spec.Name, err)
	}
	if job {
		_, failed := JobTaskFailure(service.Spec, service.JobStatus, tasks)
		return failed, nil
	}
	// UpdatedAt may follow initial task creation because of allocation metadata.
	// Filter by task template generation instead of treating UpdatedAt as a cutoff.
	if service.Spec.Mode.Replicated != nil && policy.Condition == dockerswarm.RestartPolicyConditionNone {
		_, failed := NonRestartingTaskFailure(service.Spec, tasks, service.CreatedAt)
		return failed, nil
	}
	_, failed := TerminalServiceTaskFailure(service.Spec, tasks, service.CreatedAt)
	return failed, nil
}
