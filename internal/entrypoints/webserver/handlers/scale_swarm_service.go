package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// ScaleSwarmService updates live service replicas without waiting for task convergence.
func (h *handler) ScaleSwarmService(
	ctx context.Context,
	req *generated.ScaleSwarmServiceRequest,
	params generated.ScaleSwarmServiceParams,
) (generated.ScaleSwarmServiceRes, error) {
	if req.Replicas < 0 {
		return nil, withStatusError(http.StatusBadRequest, "invalid_argument", "replicas must be a non-negative integer", nil)
	}

	replicas := uint64(req.Replicas)
	result, err := h.serviceInspector.ScaleByID(ctx, params.ServiceID, replicas)
	if err != nil {
		switch {
		case errors.Is(err, swarm.ErrServiceNotFound):
			return nil, withStatusError(http.StatusNotFound, "service_not_found", "service not found", err)
		case errors.Is(err, swarm.ErrServiceModeUnsupported):
			return nil, withStatusError(http.StatusBadRequest, "service_mode_unsupported",
				"only replicated services can be scaled", err)
		case errors.Is(err, swarm.ErrServiceUpdateConflict):
			return nil, withStatusError(http.StatusConflict, "service_update_conflict",
				"service changed while updating replicas; refresh and retry", err)
		default:
			slog.ErrorContext(ctx, "[webserver] failed to scale service", "service_id", params.ServiceID, "err", err)
			return nil, internalError(err, "unable to scale service")
		}
	}

	var event events.Event
	if replicas > result.PreviousReplicas {
		event = &events.ServiceReplicasIncreased{
			StackName: result.Stack, ServiceName: result.Service,
			PreviousReplicas: result.PreviousReplicas, CurrentReplicas: replicas,
		}
	} else if replicas < result.PreviousReplicas {
		event = &events.ServiceReplicasDecreased{
			StackName: result.Stack, ServiceName: result.Service,
			PreviousReplicas: result.PreviousReplicas, CurrentReplicas: replicas,
		}
	}
	if event != nil {
		if err = h.eventDispatcher.Publish(ctx, event); err != nil {
			slog.ErrorContext(ctx, "persist service replicas event after successful mutation",
				"service_id", params.ServiceID, "err", err)
		}
	}
	return &generated.ScaleSwarmServiceNoContent{}, nil
}
