package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
)

const cronWebSource = "web"

func (h *handler) StartCronRun(
	ctx context.Context,
	body *generated.CronStartRunRequest,
	params generated.StartCronRunParams,
) (generated.StartCronRunRes, error) {
	request, err := h.cronLaunchRequest(ctx, "start", body, params.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	request.JobID = params.JobID
	return h.launchCronRun(ctx, "start", request)
}

func (h *handler) RerunCronRun(
	ctx context.Context,
	body *generated.CronStartRunRequest,
	params generated.RerunCronRunParams,
) (generated.RerunCronRunRes, error) {
	request, err := h.cronLaunchRequest(ctx, "rerun", body, params.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	auditCronMutation(ctx, "rerun", "looking_up_original_run")
	original, err := h.cron.GetRun(ctx, params.RunID)
	if err != nil {
		return nil, auditCronRejection(ctx, "rerun", cronOperationError(err))
	}
	if original.Run == nil || original.Run.JobID == "" {
		return nil, auditCronRejection(ctx, "rerun", cronOperationError(domain.ErrUnavailable))
	}
	request.JobID, request.RerunOf = original.Run.JobID, params.RunID
	return h.launchCronRun(ctx, "rerun", request)
}

func (h *handler) ResolveCronRun(
	ctx context.Context,
	body *generated.CronResolveRunRequest,
	params generated.ResolveCronRunParams,
) (generated.ResolveCronRunRes, error) {
	const operation = "resolve"
	actor, err := h.cronActor(ctx, operation, params.IdempotencyKey, body.ServiceID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.Reason) == "" {
		return nil, auditCronRejection(ctx, operation, cronBadRequest("reason is required"))
	}
	if body.ServiceRemoved == body.ServiceVersion.IsSet() {
		return nil, auditCronRejection(ctx, operation,
			cronBadRequest("service_version is required for an existing service only"))
	}
	auditCronMutation(ctx, operation, "submitting")
	run, err := h.cron.ResolveRun(ctx, domain.ResolveRunRequest{
		RunID: params.RunID, ServiceID: body.ServiceID, ServiceVersion: cronPointer(body.ServiceVersion.Get),
		ServiceRemoved: body.ServiceRemoved, Actor: actor, Reason: body.Reason, IdempotencyKey: params.IdempotencyKey,
	})
	if err != nil {
		return nil, auditCronRejection(ctx, operation, cronOperationError(err))
	}
	response := cronRun(run)
	return &response, nil
}

func (h *handler) cronLaunchRequest(
	ctx context.Context, operation string, body *generated.CronStartRunRequest, key string,
) (domain.StartRunRequest, error) {
	actor, err := h.cronActor(ctx, operation, key, body.ServiceID)
	if err != nil {
		return domain.StartRunRequest{}, err
	}
	return domain.StartRunRequest{
		ServiceID: body.ServiceID, ServiceVersion: &body.ServiceVersion,
		Actor: actor, Source: cronWebSource, IdempotencyKey: key,
	}, nil
}

func (h *handler) cronActor(ctx context.Context, operation, key, serviceID string) (string, error) {
	if h.cron == nil {
		return "", auditCronRejection(ctx, operation, cronDisabled())
	}
	var actor string
	if h.authStrategy != config.AuthenticationStrategyNone {
		user, ok := security.UserFromContext(ctx)
		if !ok || strings.TrimSpace(user.Name) == "" {
			return "", auditCronRejection(ctx, operation,
				cronFailure(http.StatusForbidden, "forbidden", "authenticated operator is required"))
		}
		actor = user.Name
	}
	if strings.TrimSpace(key) == "" {
		return "", auditCronRejection(ctx, operation, cronBadRequest("Idempotency-Key is required"))
	}
	if strings.TrimSpace(serviceID) == "" {
		return "", auditCronRejection(ctx, operation, cronBadRequest("service_id is required"))
	}
	return actor, nil
}

func (h *handler) launchCronRun(
	ctx context.Context, operation string, request domain.StartRunRequest,
) (*generated.CronRun, error) {
	auditCronMutation(ctx, operation, "submitting")
	run, err := h.cron.StartRun(ctx, request)
	if err != nil {
		return nil, auditCronRejection(ctx, operation, cronOperationError(err))
	}
	response := cronRun(run)
	return &response, nil
}

func auditCronMutation(ctx context.Context, operation, stage string) {
	slog.InfoContext(ctx, "cron mutation attempted", "operation", operation, "source", cronWebSource, "stage", stage)
}

func auditCronRejection(ctx context.Context, operation string, failure *cronHTTPError) error {
	slog.WarnContext(ctx, "cron mutation rejected", "operation", operation, "source", cronWebSource,
		"status", failure.status, "error_code", failure.body.ErrorCode)
	return failure
}
