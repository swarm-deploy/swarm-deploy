package handlers

import (
	"context"
	"log/slog"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

func (h *handler) GetService(
	ctx context.Context,
	params generated.GetServiceParams,
) (*generated.ServiceStatusResponse, error) {
	if params.Service == "" {
		return nil, withStatusError(http.StatusNotFound, "service_not_found", "service not found", nil)
	}
	info, err := h.services.Find(ctx, servicedomain.Filter{Stacks: []string{params.Stack}, Name: params.Service})
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, withStatusError(http.StatusNotFound, "service_not_found", "service not found", nil)
	}

	resolvedSecrets, resolveErr := h.secretRelations.ResolveServiceSecrets(ctx, *info)
	if resolveErr != nil {
		slog.ErrorContext(
			ctx,
			"failed to resolve service secrets",
			slog.String("stack", params.Stack),
			slog.String("service", params.Service),
			slog.Any("error", resolveErr),
		)
	}

	return toGeneratedServiceStatusFromInfo(*info, resolvedSecrets), nil
}
