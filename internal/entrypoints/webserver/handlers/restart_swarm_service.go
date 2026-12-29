package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// RestartSwarmService restarts a replicated service or reruns a replicated job.
func (h *handler) RestartSwarmService(ctx context.Context, params generated.RestartSwarmServiceParams) error {
	service, err := h.serviceInspector.Inspect(ctx, params.ServiceID)
	if err == nil {
		serviceRef := swarm.NewServiceIDReference(service.ID)
		if service.Spec.Mode.ReplicatedJob != nil {
			err = h.serviceInspector.RerunJob(ctx, serviceRef)
		} else {
			_, err = h.serviceInspector.Restart(ctx, serviceRef)
		}
	}
	if err != nil {
		slog.ErrorContext(ctx, "[webserver] failed to restart service", "service_id", params.ServiceID, "err", err)
		return restartError(err)
	}
	stack := service.Spec.Labels["com.docker.stack.namespace"]
	name := service.Spec.Name
	if stack != "" {
		name = strings.TrimPrefix(name, stack+"_")
	}
	if err = h.eventDispatcher.Publish(ctx, &events.ServiceRestarted{StackName: stack, ServiceName: name}); err != nil {
		slog.ErrorContext(ctx, "persist service restarted event after successful mutation",
			"service_id", params.ServiceID, "err", err)
	}
	return nil
}

func restartError(err error) error {
	conflict := errors.Is(err, swarm.ErrServiceUpdateConflict) || errors.Is(err, swarm.ErrServiceConflict)
	switch {
	case errors.Is(err, swarm.ErrServiceReplicaRestore):
		// The scale-down already succeeded, even if the second update reports a version conflict.
		status := http.StatusInternalServerError
		if conflict {
			status = http.StatusConflict
		}
		return withStatusError(status, "service_restart_restore_failed",
			"failed to restore replicas after scaling to zero, check the service replica count", err)
	case errors.Is(err, swarm.ErrServiceNotFound):
		return withStatusError(http.StatusNotFound, "service_not_found", "service not found", err)
	case errors.Is(err, swarm.ErrServiceModeUnsupported):
		return withStatusError(http.StatusBadRequest, "service_mode_unsupported",
			"only replicated services and replicated jobs can be restarted", err)
	case errors.Is(err, swarm.ErrServiceZeroReplicas):
		return withStatusError(http.StatusConflict, "service_zero_replicas",
			"cannot restart a service with zero configured replicas", err)
	case conflict:
		return withStatusError(http.StatusConflict, "service_update_conflict",
			"service changed while restarting; refresh and retry", err)
	default:
		return internalError(err, "unable to restart service")
	}
}
