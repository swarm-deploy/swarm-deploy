// Package waiter observes Docker Swarm service convergence after detached applies.
package waiter

import (
	"context"
	"fmt"
	"slices"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	swarmkitapi "github.com/moby/swarmkit/v2/api"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/services"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm/consts"
)

func (w *ServiceWaiter) observeService(
	ctx context.Context, name string, baseline, service swarm.StackService, unresolved bool,
	expected dockerswarm.ServiceSpec, generation services.UpdateGeneration,
) (ServiceProgress, error) {
	if generation.ServiceID == service.ID {
		generation = services.ResolveUpdateGeneration(generation, service.PreviousSpec, service.ServiceSpec)
	}
	managed, err := services.ReplicasManaged(expected)
	if err != nil {
		return ServiceProgress{Name: name, State: ServicePending}, fmt.Errorf("service %s replicas ownership: %w", name, err)
	}
	if !managed {
		return w.observeExternalService(ctx, name, baseline, service, unresolved, expected, generation)
	}
	progress := evaluateService(name, baseline, service, nil, unresolved, expected, nil, generation)
	if service.ID == "" {
		return progress, nil
	}
	_, terminal := terminalUpdateFailure(service.UpdateStatus)
	terminal = terminal && !restoredCompletedRollback(baseline, service, expected)
	if terminal && progress.State != ServiceFailed {
		return progress, nil // The status belongs to the previous rollout.
	}
	if !terminal && service.Mode != consts.ServiceModeReplicated && service.Mode != consts.ServiceModeGlobal &&
		service.Mode != consts.ServiceModeReplicatedJob && service.Mode != consts.ServiceModeGlobalJob {
		return progress, nil
	}
	tasks, err := w.services.ListTasks(ctx, service.ID)
	if err != nil {
		progress.taskLookupFailed = true
		if terminal {
			progress.Message += "; task diagnostics unavailable"
			return progress, nil
		}
		progress.State = ServicePending
		progress.Message = boundedDiagnostic(fmt.Sprintf("list tasks: %v", err))
		return progress, fmt.Errorf("list tasks for service %s: %w", name, err)
	}
	var nodes []swarm.Node
	var nodesObserved bool
	var placementNodes map[string]*swarmkitapi.Node
	mode := serviceVerificationMode(baseline, service, unresolved, generation)
	if restoredCompletedRollback(baseline, service, expected) {
		mode = serviceVerificationMode(baseline, service, false, services.UpdateGeneration{})
	}
	if needsPlacementNodes(mode, service.ServiceSpec.TaskTemplate, tasks) {
		nodes, err = w.nodes.List(ctx)
		if err != nil {
			return taskNodeLookupFailure(progress, name, "placement", err)
		}
		nodesObserved = true
		placementNodes = placementNodesByID(nodes)
	}
	progress = evaluateService(name, baseline, service, tasks, unresolved, expected, placementNodes, generation)
	if !progress.needsGlobalNodes {
		return progress, nil
	}
	if !nodesObserved {
		nodes, err = w.nodes.List(ctx)
		if err != nil {
			return taskNodeLookupFailure(progress, name, "tasks", err)
		}
	}
	tasks = enrichGlobalTaskNodes(tasks, nodes)
	progress = evaluateService(name, baseline, service, tasks, unresolved, expected, placementNodes, generation)
	progress.needsGlobalNodes = false // Missing nodes in a complete snapshot are not eligible.
	return progress, nil
}

func taskNodeLookupFailure(progress ServiceProgress, service, purpose string, err error) (ServiceProgress, error) {
	progress.State = ServicePending
	progress.taskLookupFailed = true
	progress.needsGlobalNodes = false
	progress.Message = boundedDiagnostic(fmt.Sprintf("list nodes: %v", err))
	return progress, fmt.Errorf("list nodes for service %s %s: %w", service, purpose, err)
}

func needsPlacementNodes(
	mode services.VerificationMode, template dockerswarm.TaskSpec, tasks []swarm.ServiceTask,
) bool {
	if mode != services.VerifyExistingTasks && mode != services.VerifyPlacementCompatibleTasks {
		return false
	}
	return slices.ContainsFunc(tasks, func(task swarm.ServiceTask) bool {
		comparison := task.Spec.CompareServiceTemplate(template)
		return task.DesiredState == swarm.TaskStateRunning && task.CurrentState == swarm.TaskStateRunning &&
			(comparison.PlacementOnly() || (mode == services.VerifyPlacementCompatibleTasks && comparison.Equal()))
	})
}

func enrichGlobalTaskNodes(tasks []swarm.ServiceTask, nodes []swarm.Node) []swarm.ServiceTask {
	byID := make(map[string]*swarm.Node, len(nodes))
	for i := range nodes {
		byID[nodes[i].ID] = &nodes[i]
	}
	enriched := slices.Clone(tasks)
	for i := range enriched {
		if enriched[i].NodeInfo == nil && enriched[i].Node != "" {
			enriched[i].NodeInfo = byID[enriched[i].Node]
			enriched[i].NodeInfoKnown = true
		}
	}
	return enriched
}
