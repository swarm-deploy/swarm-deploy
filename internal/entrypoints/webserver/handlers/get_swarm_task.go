package handlers

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/artarts36/envmasker"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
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
	resolver := h.taskTemplates(ctx, task)
	mapped := make([]generated.EnvironmentVariable, 0, len(task.Environment))
	for _, entry := range task.Environment {
		name, value, _ := strings.Cut(entry, "=")
		resolved, ok := resolver.expand(value)
		_, sensitive := envmasker.Mask(name, value)
		if sensitive {
			value = base64.StdEncoding.EncodeToString([]byte(value))
			resolved = base64.StdEncoding.EncodeToString([]byte(resolved))
		}
		item := generated.EnvironmentVariable{Name: name, Value: value, Encoded: sensitive}
		if ok {
			item.ResolvedValue.SetTo(resolved)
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
