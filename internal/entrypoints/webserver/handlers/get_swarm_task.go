package handlers

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/envreader"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// GetSwarmTask returns inspected Docker task details with recoverable sensitive environment values.
func (h *handler) GetSwarmTask(
	ctx context.Context,
	params generated.GetSwarmTaskParams,
) (*generated.SwarmTaskDetailsHeaders, error) {
	task, err := h.serviceInspector.GetTask(ctx, params.TaskID)
	if errors.Is(err, swarm.ErrTaskNotFound) {
		return nil, withStatusError(http.StatusNotFound, "task_not_found", "task not found", err)
	}
	if err != nil {
		slog.ErrorContext(
			ctx,
			"[webserver] failed to inspect swarm task",
			slog.String("task_id", params.TaskID),
			slog.Any("err", err),
		)

		return nil, internalError(err, "unable to get swarm task")
	}

	return &generated.SwarmTaskDetailsHeaders{
		CacheControl: "no-store",
		Response:     toGeneratedSwarmTaskDetails(task, h.taskEnvironment(ctx, task)),
	}, nil
}

func toGeneratedSwarmTaskDetails(
	task swarm.ServiceTaskDetails, environment []generated.EnvironmentVariable,
) generated.SwarmTaskDetails {
	mapped := generated.SwarmTaskDetails{
		ID:           task.ID,
		ServiceID:    task.ServiceID,
		NodeID:       task.NodeID,
		Slot:         int64(task.Slot),
		DesiredState: string(task.DesiredState),
		CurrentState: string(task.CurrentState),
		CreatedAt:    task.CreatedAt,
		UpdatedAt:    task.UpdatedAt,
		ContainerID:  task.ContainerID,
		Image:        task.Image,
		Environment:  environment,
	}
	if task.Error != "" {
		mapped.Error = generated.NewOptString(task.Error)
	}
	if task.ExitCode != nil {
		mapped.ExitCode = generated.NewOptInt64(int64(*task.ExitCode))
	}
	if task.Reservations != nil {
		mapped.Reservations = generated.NewOptSwarmTaskResources(toGeneratedTaskResources(*task.Reservations))
	}
	if task.Limits != nil {
		mapped.Limits = generated.NewOptSwarmTaskResources(toGeneratedTaskResources(*task.Limits))
	}

	return mapped
}

func (h *handler) taskEnvironment(ctx context.Context, task swarm.ServiceTaskDetails) []generated.EnvironmentVariable {
	variables := envreader.ReadTask(ctx, task, h.services, h.nodes)
	mapped := make([]generated.EnvironmentVariable, 0, len(variables))
	for _, v := range variables {
		item := generated.EnvironmentVariable{Name: v.Name, Value: v.Value, Encoded: v.Sensitive}
		if v.ResolvedValue != nil {
			item.ResolvedValue.SetTo(*v.ResolvedValue)
		}
		if v.Sensitive {
			item.Value = base64.StdEncoding.EncodeToString([]byte(item.Value))
			if item.ResolvedValue.Set {
				item.ResolvedValue.SetTo(base64.StdEncoding.EncodeToString([]byte(item.ResolvedValue.Value)))
			}
		}
		mapped = append(mapped, item)
	}
	return mapped
}

func toGeneratedTaskResources(resources swarm.TaskResources) generated.SwarmTaskResources {
	return generated.SwarmTaskResources{
		NanoCpus:    resources.NanoCPUs,
		MemoryBytes: resources.MemoryBytes,
	}
}
