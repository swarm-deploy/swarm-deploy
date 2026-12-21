// Package waiter observes Docker Swarm service convergence after detached applies.
package waiter

import (
	"fmt"
	"reflect"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	swarmkitapi "github.com/moby/swarmkit/v2/api"
	"github.com/moby/swarmkit/v2/manager/constraint"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/services"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm/consts"
)

const waitingForUpdateStatus = "waiting for current rolling update status"

func evaluateService(
	name string, baseline, service swarm.StackService, tasks []swarm.ServiceTask, unresolved bool,
	expected dockerswarm.ServiceSpec, placementNodes map[string]*swarmkitapi.Node, generation services.UpdateGeneration,
) ServiceProgress {
	if service.ID == "" {
		return ServiceProgress{Name: name, State: ServicePending, Message: "waiting for service to appear"}
	}

	desired := serviceDesiredTasks(service)
	progress := ServiceProgress{
		ServiceID: service.ID, Name: name, State: ServicePending, Desired: desired,
	}
	restored := restoredCompletedRollback(baseline, service, expected)
	if restored {
		generation = services.UpdateGeneration{}
	}
	reference := baseline
	if generation.ServiceID != "" {
		reference.ID = generation.ServiceID
		reference.UpdatedAt = generation.After
	}
	if specificationMetadataPending(baseline, reference, service, generation) {
		progress.Message = "waiting for current service metadata"
		return progress
	}
	if generation.ServiceID == service.ID && !generation.After.IsZero() {
		// The persisted pre-write boundary survives a baseline captured after apply.
		baseline.UpdatedAt = generation.After
	}

	if updateProgress, terminal := terminalServiceUpdateProgress(baseline, service, tasks, restored, progress); terminal {
		return updateProgress
	}
	if expected.Name != "" && !services.SpecsEqual(service.ServiceSpec, expected) {
		progress.Message = "waiting for expected service specification"
		return progress
	}
	if service.Mode == consts.ServiceModeReplicatedJob || service.Mode == consts.ServiceModeGlobalJob {
		return jobProgress(progress, baseline, service, tasks)
	}
	if service.Mode != consts.ServiceModeReplicated && service.Mode != consts.ServiceModeGlobal {
		progress.State = ServiceFailed
		progress.Message = boundedDiagnostic(fmt.Sprintf("unsupported service mode %q", service.Mode))
		return progress
	}
	unresolved = unresolved && !restored
	mode := serviceVerificationMode(baseline, service, unresolved, generation)
	desired = observedDesiredTasks(service, tasks)
	progress.Desired = desired
	if desired == 0 {
		return zeroDesiredServiceEvaluation(baseline, service, progress, tasks, mode, placementNodes)
	}

	// A no-op sync of the restored spec verifies its existing tasks, even when
	// an earlier failed desired spec left an unresolved verification obligation.
	cutoff, generationPending := verificationTaskCutoff(baseline, service, mode, unresolved, generation)
	if generationPending {
		progress.Message = waitingForUpdateStatus
		return progress
	}

	return runningServiceProgress(progress, service, tasks, mode, cutoff, placementNodes)
}

func zeroDesiredServiceEvaluation(
	baseline, service swarm.StackService, progress ServiceProgress, tasks []swarm.ServiceTask,
	mode services.VerificationMode, placementNodes map[string]*swarmkitapi.Node,
) ServiceProgress {
	if service.Mode != consts.ServiceModeGlobal {
		return zeroDesiredServiceProgress(baseline, service, progress, tasks)
	}
	// Matching task specs identify the global generation even before Swarm
	// publishes rolling-update metadata. Inspect terminal and restart-delay
	// tasks before accepting an empty scheduler count.
	evaluated := runningServiceProgress(progress, service, tasks, mode, service.CreatedAt, placementNodes)
	if evaluated.Desired != 0 || evaluated.State == ServiceFailed {
		return evaluated
	}
	return zeroDesiredServiceProgress(baseline, service, evaluated, tasks)
}

func zeroDesiredServiceProgress(
	baseline, service swarm.StackService, progress ServiceProgress, tasks []swarm.ServiceTask,
) ServiceProgress {
	if globalSchedulerPending(baseline, service, progress.Desired) {
		progress.State = ServicePending
		progress.Message = "waiting for global scheduler to create tasks"
		return progress
	}
	return zeroDesiredProgress(progress, tasks)
}

func runningServiceProgress(
	progress ServiceProgress, service swarm.StackService, tasks []swarm.ServiceTask,
	mode services.VerificationMode, cutoff time.Time, placementNodes map[string]*swarmkitapi.Node,
) ServiceProgress {
	progress.Running = countVerifiedRunningTasks(
		tasks, service.ServiceSpec.TaskTemplate, mode, cutoff, placementNodes,
	)
	observations := services.ObserveServiceTasks(service.ServiceSpec, tasks, cutoff)
	progress.startup = &startupObservation{cutoff: cutoff, tasks: observations}
	if failed, terminal := services.TerminalServiceTaskFailure(service.ServiceSpec, tasks, cutoff); terminal {
		progress.failTask(failed, "task failed with no restarts remaining")
		return progress
	}
	updating := updatePending(service.UpdateStatus)
	desired := countDesiredTasks(tasks)
	restarting := false
	if service.Mode == consts.ServiceModeGlobal {
		// SwarmKit sets DesiredState=Ready during restart delay and omits the
		// replacement from DesiredTasks. It is still an unfinished rollout.
		waiting, additional := globalRestartingTasks(tasks, observations)
		restarting = waiting
		progress.Desired = max(progress.Desired, desired+additional)
		progress.needsGlobalNodes = globalTasksNeedNodes(service.ServiceSpec.TaskTemplate, tasks, cutoff, false)
	}
	if !updating && !restarting &&
		progress.Running == progress.Desired && desired == progress.Desired {
		progress.State = ServiceReady
		progress.Message = "service converged"
		return progress
	}

	progress.pendingSchedulingFault(tasks, service.ServiceSpec.TaskTemplate, cutoff)
	if service.Mode == consts.ServiceModeGlobal && !progress.needsGlobalNodes {
		progress.needsGlobalNodes = globalTasksNeedNodes(service.ServiceSpec.TaskTemplate, tasks, cutoff, true)
	}
	failed := progress.pendingFailureFaults(observations)
	if updating {
		progress.Message = updateProgressMessage(service.UpdateStatus)
		return progress
	}
	progress.Message = boundedDiagnostic(fmt.Sprintf(
		"waiting for current tasks: %d/%d running%s",
		progress.Running,
		progress.Desired,
		formatTaskDiagnostic(failed),
	))
	return progress
}

func terminalServiceUpdateProgress(
	baseline, service swarm.StackService,
	tasks []swarm.ServiceTask,
	restored bool,
	progress ServiceProgress,
) (ServiceProgress, bool) {
	message, failed := terminalUpdateFailure(service.UpdateStatus)
	if !failed || restored {
		return progress, false
	}
	if baseline.ID == service.ID && serviceChanged(baseline, service) &&
		reflect.DeepEqual(baseline.UpdateStatus, service.UpdateStatus) &&
		!service.UpdateStatus.StartedAt.After(baseline.UpdatedAt) {
		progress.Message = "waiting for current update status; previous update was " + string(service.UpdateStatus.State)
		return progress, true
	}
	task := terminalFailureTask(tasks, service.UpdateStatus.Message, terminalTaskCutoff(baseline, service))
	progress.failTask(task, message)
	return progress, true
}

func restoredCompletedRollback(baseline, service swarm.StackService, expected dockerswarm.ServiceSpec) bool {
	// Only a rollback already completed before this apply may be stale. A new
	// rollback, retry generation, or a different desired spec must still fail.
	return expected.Name != "" && baseline.ID == service.ID && !serviceChanged(baseline, service) &&
		service.UpdateStatus != nil && service.UpdateStatus.State == swarm.ServiceUpdateStateRollbackCompleted &&
		reflect.DeepEqual(baseline.UpdateStatus, service.UpdateStatus) &&
		services.SpecsEqual(service.ServiceSpec, expected)
}

func serviceDesiredTasks(service swarm.StackService) uint64 {
	if service.Mode == consts.ServiceModeReplicated && service.Replicas != nil {
		return *service.Replicas
	}
	return service.DesiredTasks
}

func observedDesiredTasks(service swarm.StackService, tasks []swarm.ServiceTask) uint64 {
	desired := serviceDesiredTasks(service)
	if service.Mode != consts.ServiceModeGlobal {
		return desired
	}
	desiredFromTasks := countDesiredTasks(tasks)
	if desiredFromTasks > desired {
		return desiredFromTasks
	}
	return desired
}

func globalSchedulerPending(
	baseline swarm.StackService,
	service swarm.StackService,
	desired uint64,
) bool {
	if service.Mode != consts.ServiceModeGlobal || desired != 0 {
		return false
	}
	if baseline.ID == "" || baseline.ID != service.ID {
		return true
	}
	return baseline.DesiredTasks > 0 || !reflect.DeepEqual(
		baseline.ServiceSpec.TaskTemplate.Placement,
		service.ServiceSpec.TaskTemplate.Placement,
	)
}

func zeroDesiredProgress(progress ServiceProgress, tasks []swarm.ServiceTask) ServiceProgress {
	active := countActiveTasks(tasks)
	if active == 0 {
		progress.State = ServiceReady
		progress.Message = "service converged"
		return progress
	}
	progress.Message = fmt.Sprintf("waiting for active tasks to stop: %d remaining", active)
	return progress
}

func countDesiredTasks(tasks []swarm.ServiceTask) uint64 {
	var count uint64
	for _, task := range tasks {
		if task.DesiredState == swarm.TaskStateRunning {
			count++
		}
	}
	return count
}

func countActiveTasks(tasks []swarm.ServiceTask) uint64 {
	var count uint64
	for _, task := range tasks {
		if taskIsActive(task.CurrentState) {
			count++
		}
	}
	return count
}

func taskIsActive(state swarm.TaskState) bool {
	switch state {
	case swarm.TaskStateNew,
		swarm.TaskStateAllocated,
		swarm.TaskStatePending,
		swarm.TaskStateAssigned,
		swarm.TaskStateAccepted,
		swarm.TaskStatePreparing,
		swarm.TaskStateReady,
		swarm.TaskStateStarting,
		swarm.TaskStateRunning:
		return true
	case swarm.TaskStateComplete,
		swarm.TaskStateShutdown,
		swarm.TaskStateFailed,
		swarm.TaskStateRejected,
		swarm.TaskStateRemove,
		swarm.TaskStateOrphaned:
		return false
	default:
		return true
	}
}

func countCurrentRunningTasks(tasks []swarm.ServiceTask, requireCurrentGeneration bool, cutoff time.Time) uint64 {
	var count uint64
	for _, task := range tasks {
		if task.DesiredState != swarm.TaskStateRunning || task.CurrentState != swarm.TaskStateRunning {
			continue
		}
		if requireCurrentGeneration && task.CreatedAt.Before(cutoff) {
			continue
		}
		count++
	}
	return count
}

func taskGenerationCutoff(
	baseline swarm.StackService,
	service swarm.StackService,
) (time.Time, bool) {
	if baseline.ID == "" || baseline.ID != service.ID {
		return service.CreatedAt, false
	}
	if service.UpdateStatus == nil || service.UpdateStatus.StartedAt.IsZero() ||
		!service.UpdateStatus.StartedAt.After(baseline.UpdatedAt) {
		return time.Time{}, true
	}
	return service.UpdateStatus.StartedAt, false
}

func terminalUpdateFailure(status *swarm.ServiceUpdateStatus) (string, bool) {
	if status == nil {
		return "", false
	}
	switch status.State {
	case swarm.ServiceUpdateStateFailed, swarm.ServiceUpdateStatePaused, swarm.ServiceUpdateStateRollbackStarted,
		swarm.ServiceUpdateStateRollbackPaused, swarm.ServiceUpdateStateRollbackCompleted:
		message := "service update is " + string(status.State)
		if diagnostic := boundedDiagnostic(status.Message); diagnostic != "" {
			message += ": " + diagnostic
		}
		return message, true
	case swarm.ServiceUpdateStateUpdating, swarm.ServiceUpdateStateCompleted:
		return "", false
	default:
		return "", false
	}
}

func updatePending(status *swarm.ServiceUpdateStatus) bool {
	if status == nil {
		return false
	}
	switch status.State {
	case swarm.ServiceUpdateStatePaused, swarm.ServiceUpdateStateRollbackStarted,
		swarm.ServiceUpdateStateRollbackPaused, swarm.ServiceUpdateStateRollbackCompleted:
		return false
	case swarm.ServiceUpdateStateUpdating:
		return true
	case swarm.ServiceUpdateStateCompleted:
		return false
	default:
		return true
	}
}

func updateProgressMessage(status *swarm.ServiceUpdateStatus) string {
	message := "waiting for rolling update to complete"
	if status != nil && boundedDiagnostic(status.Message) != "" {
		message += ": " + boundedDiagnostic(status.Message)
	}
	return message
}

// serviceVerificationMode retains unresolved obligations across later writes.
// Legacy receipts fall back to the accepted transition in Docker's PreviousSpec.
func serviceVerificationMode(
	baseline, service swarm.StackService, unresolved bool, generation services.UpdateGeneration,
) services.VerificationMode {
	if baseline.ID == "" || baseline.ID != service.ID || service.UpdatedAt.Before(baseline.UpdatedAt) {
		return services.VerifyNewGeneration
	}
	mode := services.ClassifyVerification(baseline.ServiceSpec, service.ServiceSpec)
	// A later non-replacing write cannot weaken an unresolved obligation.
	if generation.ServiceID == service.ID && generation.Mode > mode {
		return generation.Mode
	}
	if mode != services.VerifyExistingTasks || (!unresolved && generation.ServiceID == "") {
		return mode
	}
	if service.PreviousSpec != nil {
		return services.ClassifyVerification(*service.PreviousSpec, service.ServiceSpec)
	}
	return services.VerifyNewGeneration
}

func verificationTaskCutoff(
	baseline, service swarm.StackService, mode services.VerificationMode, unresolved bool,
	generation services.UpdateGeneration,
) (time.Time, bool) {
	if mode != services.VerifyNewGeneration {
		return time.Time{}, false
	}
	if generation.ServiceID == service.ID && !generation.After.IsZero() {
		baseline.UpdatedAt = generation.After
		if !generation.TasksAfter.IsZero() {
			// A later non-replacing write can cancel the old updater with clean
			// slots and leave no UpdateStatus. Its accepted metadata plus all tasks
			// from the original generation establish convergence in that case.
			if service.UpdateStatus == nil {
				return generation.TasksAfter, false
			}
			_, pending := taskGenerationCutoff(baseline, service)
			return generation.TasksAfter, pending
		}
		return taskGenerationCutoff(baseline, service)
	}
	if !unresolved || baseline.ID == "" || baseline.ID != service.ID ||
		services.ClassifyVerification(baseline.ServiceSpec, service.ServiceSpec) != services.VerifyExistingTasks {
		return taskGenerationCutoff(baseline, service)
	}
	if service.UpdatedAt.Before(baseline.UpdatedAt) {
		return time.Time{}, true
	}
	// An unchanged initial spec has its creation generation, including after recovery.
	if service.UpdateStatus == nil && baseline.UpdateStatus == nil &&
		service.PreviousSpec == nil && baseline.PreviousSpec == nil &&
		service.ServiceSpec.TaskTemplate.ForceUpdate == 0 && !service.CreatedAt.IsZero() {
		return service.CreatedAt, false
	}
	if service.UpdateStatus == nil || service.UpdateStatus.StartedAt.IsZero() {
		return time.Time{}, true
	}
	// Legacy unresolved endpoint writes have no durable boundary. Their unchanged
	// task templates cannot distinguish a historical rollout, so require fresh evidence.
	if service.PreviousSpec != nil && swarm.NewTaskSpec(service.PreviousSpec.TaskTemplate).
		CompareServiceTemplate(service.ServiceSpec.TaskTemplate).Equal() {
		return taskGenerationCutoff(baseline, service)
	}
	return service.UpdateStatus.StartedAt, false
}

func countVerifiedRunningTasks(
	tasks []swarm.ServiceTask, template dockerswarm.TaskSpec, mode services.VerificationMode,
	cutoff time.Time, nodes map[string]*swarmkitapi.Node,
) uint64 {
	switch mode {
	case services.VerifyExistingTasks, services.VerifyPlacementCompatibleTasks:
		return countPlacementCompatibleRunningTasks(tasks, template, nodes, mode == services.VerifyPlacementCompatibleTasks)
	case services.VerifyNewGeneration:
		return countMatchingCurrentRunningTasks(tasks, template, cutoff)
	case services.VerifyUnspecified:
		return 0
	default:
		return 0
	}
}

func countMatchingCurrentRunningTasks(
	tasks []swarm.ServiceTask,
	template dockerswarm.TaskSpec,
	cutoff time.Time,
) uint64 {
	var count uint64
	for _, task := range tasks {
		if task.DesiredState == swarm.TaskStateRunning && task.CurrentState == swarm.TaskStateRunning &&
			!task.CreatedAt.Before(cutoff) && task.Spec.CompareServiceTemplate(template).Equal() {
			count++
		}
	}
	return count
}

func countPlacementCompatibleRunningTasks(
	tasks []swarm.ServiceTask,
	template dockerswarm.TaskSpec,
	nodes map[string]*swarmkitapi.Node,
	requireNodeMatch bool,
) uint64 {
	var constraints []constraint.Constraint
	if template.Placement != nil {
		parsed, err := constraint.Parse(template.Placement.Constraints)
		if err != nil {
			return 0
		}
		constraints = parsed
	}

	var count uint64
	for _, task := range tasks {
		if task.DesiredState != swarm.TaskStateRunning || task.CurrentState != swarm.TaskStateRunning {
			continue
		}
		comparison := task.Spec.CompareServiceTemplate(template)
		// Metadata-only writes can verify exact matches without a node lookup.
		if comparison.Equal() && !requireNodeMatch {
			count++
			continue
		}
		if (comparison.Equal() || comparison.PlacementOnly()) &&
			nodeMatchesConstraints(constraints, nodes[task.Node]) {
			count++
		}
	}
	return count
}

func nodeMatchesConstraints(constraints []constraint.Constraint, node *swarmkitapi.Node) bool {
	return node != nil && constraint.NodeMatches(constraints, node)
}

func placementNodesByID(nodes []swarm.Node) map[string]*swarmkitapi.Node {
	mapped := make(map[string]*swarmkitapi.Node, len(nodes))
	for _, node := range nodes {
		mapped[node.ID] = node.ConstraintNode()
	}
	return mapped
}
