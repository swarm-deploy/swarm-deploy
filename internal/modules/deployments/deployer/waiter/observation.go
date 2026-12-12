// Package waiter observes Docker Swarm service convergence after detached applies.
package waiter

import (
	"context"
	"fmt"
	"slices"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	swarmkitapi "github.com/moby/swarmkit/v2/api"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/services"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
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
	if !terminal && service.Mode != replicatedServiceMode && service.Mode != globalServiceMode &&
		service.Mode != replicatedJobServiceMode && service.Mode != globalJobServiceMode {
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
	tasks, placementNodes, progress, err := w.resolveTaskNodes(
		ctx, name, baseline, service, unresolved, expected, generation, terminal, tasks, progress,
	)
	if err != nil {
		return progress, err
	}
	return evaluateService(name, baseline, service, tasks, unresolved, expected, placementNodes, generation), nil
}

func (w *ServiceWaiter) resolveTaskNodes(
	ctx context.Context, name string, baseline, service swarm.StackService, unresolved bool,
	expected dockerswarm.ServiceSpec, generation services.UpdateGeneration,
	terminal bool, tasks []swarm.ServiceTask, progress ServiceProgress,
) ([]swarm.ServiceTask, map[string]*swarmkitapi.Node, ServiceProgress, error) {
	restored := restoredCompletedRollback(baseline, service, expected)
	evalGeneration := generation
	if restored {
		evalGeneration = services.UpdateGeneration{}
	}
	evalUnresolved := unresolved && !restored
	mode := serviceVerificationMode(baseline, service, evalUnresolved, evalGeneration)
	needPlacementNodes := needsPlacementNodes(mode, service.ServiceSpec.TaskTemplate, tasks)
	cutoff, generationPending := verificationTaskCutoff(baseline, service, mode, evalUnresolved, evalGeneration)
	needGlobalTaskNodes := needsGlobalTaskNodeEnrichment(service, expected, terminal, generationPending, tasks, cutoff)
	if !needPlacementNodes && !needGlobalTaskNodes {
		return tasks, nil, progress, nil
	}
	nodes, listErr := w.nodes.List(ctx)
	if listErr != nil {
		progress.State = ServicePending
		progress.taskLookupFailed = true
		progress.Message = boundedDiagnostic(fmt.Sprintf("list nodes: %v", listErr))
		if needPlacementNodes {
			return nil, nil, progress, fmt.Errorf("list nodes for service %s placement: %w", name, listErr)
		}
		return nil, nil, progress, fmt.Errorf("list nodes for service %s tasks: %w", name, listErr)
	}
	var placementNodes map[string]*swarmkitapi.Node
	if needPlacementNodes {
		placementNodes = placementNodesByID(nodes)
	}
	if needGlobalTaskNodes {
		tasks = enrichGlobalTaskNodes(tasks, nodes)
	}
	return tasks, placementNodes, progress, nil
}

func needsGlobalTaskNodeEnrichment(
	service swarm.StackService, expected dockerswarm.ServiceSpec,
	terminal, generationPending bool, tasks []swarm.ServiceTask, cutoff time.Time,
) bool {
	if terminal || generationPending || service.Mode != globalServiceMode {
		return false
	}
	if expected.Name != "" && !services.SpecsEqual(service.ServiceSpec, expected) {
		return false
	}
	return needsGlobalTaskNodes(service.ServiceSpec.TaskTemplate, tasks, cutoff)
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

func needsGlobalTaskNodes(
	template dockerswarm.TaskSpec, tasks []swarm.ServiceTask, cutoff time.Time,
) bool {
	return slices.ContainsFunc(tasks, func(task swarm.ServiceTask) bool {
		if task.Node == "" || task.NodeInfo != nil || task.CreatedAt.Before(cutoff) {
			return false
		}
		if task.CurrentState != swarm.TaskStateFailed && task.CurrentState != swarm.TaskStateRejected &&
			task.CurrentState != swarm.TaskStateOrphaned {
			return false
		}
		return task.Spec.CompareServiceTemplate(template).Equal()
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
		}
	}
	return enriched
}
