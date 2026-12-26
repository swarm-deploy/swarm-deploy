package waiter

import (
	"slices"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/services"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

func globalRestartingTasks(
	tasks []swarm.ServiceTask, observations map[string]services.ServiceTaskObservation,
) (bool, uint64) {
	runningNodes := make(map[string]struct{}, len(tasks))
	for _, task := range tasks {
		if task.Node != "" && task.DesiredState == swarm.TaskStateRunning {
			runningNodes[task.Node] = struct{}{}
		}
	}
	var additional uint64
	restarting := false
	for node, history := range observations {
		task := history.Latest
		if task.NodeInfo == nil || !waitingForGlobalRestart(task) {
			continue
		}
		restarting = true
		if _, present := runningNodes[node]; !present {
			additional++
		}
	}
	return restarting, additional
}

func globalTasksNeedNodes(
	template dockerswarm.TaskSpec, tasks []swarm.ServiceTask, cutoff time.Time, includeFailures bool,
) bool {
	return slices.ContainsFunc(tasks, func(task swarm.ServiceTask) bool {
		if task.Node == "" || task.NodeInfo != nil || task.NodeInfoKnown || task.CreatedAt.Before(cutoff) ||
			!task.Spec.CompareServiceTemplate(template).Equal() {
			return false
		}
		return waitingForGlobalRestart(task) || (includeFailures && (task.CurrentState == swarm.TaskStateFailed ||
			task.CurrentState == swarm.TaskStateRejected || task.CurrentState == swarm.TaskStateOrphaned))
	})
}

func waitingForGlobalRestart(task swarm.ServiceTask) bool {
	if task.DesiredState != swarm.TaskStateReady {
		return false
	}
	switch task.CurrentState {
	case swarm.TaskStateNew, swarm.TaskStateAllocated, swarm.TaskStatePending, swarm.TaskStateAssigned,
		swarm.TaskStateAccepted, swarm.TaskStatePreparing, swarm.TaskStateReady, swarm.TaskStateStarting:
		return true
	case swarm.TaskStateRejected:
		// Prepare can reject the image before Swarm advances DesiredState to Running.
		return true
	case swarm.TaskStateRunning, swarm.TaskStateComplete, swarm.TaskStateShutdown, swarm.TaskStateFailed,
		swarm.TaskStateRemove, swarm.TaskStateOrphaned:
		return false
	}
	return false
}
