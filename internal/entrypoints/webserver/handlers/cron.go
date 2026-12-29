package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
)

func (h *handler) ListCronRuns(
	ctx context.Context,
	params generated.ListCronRunsParams,
) (generated.ListCronRunsRes, error) {
	if h.cron == nil {
		return nil, cronDisabled()
	}
	if strings.TrimSpace(params.ServiceName) == "" {
		return nil, cronBadRequest("service_name is required")
	}
	value, err := h.cron.ListServiceRuns(ctx, params.ServiceName, params.StackName.Value, params.Cursor.Value)
	if err != nil {
		return nil, cronOperationError(err)
	}
	response := cronListRunsResult(value)
	return &response, nil
}

func (h *handler) ListCronRunArtifacts(
	ctx context.Context,
	params generated.ListCronRunArtifactsParams,
) (generated.ListCronRunArtifactsRes, error) {
	if h.cron == nil {
		return nil, cronDisabled()
	}
	query := domain.ArtifactsQuery{Cursor: params.Cursor.Value}
	value, err := h.cron.ListRunArtifacts(ctx, params.RunID, query)
	if err != nil {
		return nil, cronOperationError(err)
	}
	response := cronListArtifactsResult(value)
	return &response, nil
}

func cronFailure(status int, code faults.Code, message string) *generated.APIErrorStatusCode {
	return httpresponse.WithCode(status, code, message, nil).APIError()
}

func cronDisabled() *generated.APIErrorStatusCode {
	return cronFailure(http.StatusNotFound, "cron_disabled", "Cron Controller integration is disabled")
}

func cronBadRequest(message string) *generated.APIErrorStatusCode {
	return cronFailure(http.StatusBadRequest, "invalid_argument", message)
}

func cronOperationError(err error) *generated.APIErrorStatusCode {
	var response *generated.APIErrorStatusCode
	switch {
	case errors.Is(err, domain.ErrNotFound):
		response = cronFailure(http.StatusNotFound, "not_found", domain.ErrNotFound.Error())
	case errors.Is(err, domain.ErrInvalidArgument):
		response = cronBadRequest(domain.ErrInvalidArgument.Error())
	case errors.Is(err, domain.ErrConflict):
		response = cronFailure(http.StatusConflict, "conflict", domain.ErrConflict.Error())
	case errors.Is(err, domain.ErrUnprocessable):
		response = cronFailure(http.StatusUnprocessableEntity, "unprocessable_entity", domain.ErrUnprocessable.Error())
	default:
		response = cronFailure(http.StatusServiceUnavailable, "cron_unavailable", domain.ErrUnavailable.Error())
	}
	var detail *domain.OperationError
	if errors.As(err, &detail) {
		response.Response.Reason = httpresponse.OptString(detail.Reason)
		response.Response.BlockingRunID = httpresponse.OptString(detail.BlockingRunID)
	}
	return response
}
