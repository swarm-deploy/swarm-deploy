package handlers

import (
	"context"
	"log/slog"
	"strings"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
)

func (h *handler) StartCronRun(
	ctx context.Context,
	params generated.StartCronRunParams,
) (generated.StartCronRunRes, error) {
	if h.cron == nil {
		return nil, cronDisabled()
	}
	if strings.TrimSpace(params.IdempotencyKey) == "" {
		return nil, cronBadRequest("Idempotency-Key is required")
	}
	if strings.TrimSpace(params.ServiceID) == "" {
		return nil, cronBadRequest("service ID is required")
	}
	var actor string
	if user, ok := security.UserFromContext(ctx); ok {
		actor = strings.TrimSpace(user.Name)
	}
	slog.InfoContext(ctx, "cron mutation attempted", "operation", "start", "source", "web", "stage", "submitting")
	runID, err := h.cron.StartServiceRun(ctx, params.ServiceID, actor, params.IdempotencyKey)
	if err != nil {
		failure := cronOperationError(err)
		slog.WarnContext(ctx, "cron mutation rejected", "operation", "start", "source", "web",
			"status", failure.StatusCode, "error_code", failure.Response.ErrorCode)
		return nil, failure
	}
	return &generated.CronStartRunResult{RunID: runID}, nil
}
