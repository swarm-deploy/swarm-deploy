package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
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

type cronHTTPError struct {
	status int
	body   generated.CronError
}

func (e *cronHTTPError) Error() string { return e.body.ErrorCode }

func cronFailure(status int, code, message string) *cronHTTPError {
	return &cronHTTPError{status: status, body: generated.CronError{ErrorCode: code, ErrorMessage: message}}
}

func cronDisabled() *cronHTTPError {
	return cronFailure(http.StatusNotFound, "cron_disabled", "Cron Controller integration is disabled")
}

func cronBadRequest(message string) *cronHTTPError {
	return cronFailure(http.StatusBadRequest, "invalid_argument", message)
}

func cronOperationError(err error) *cronHTTPError {
	var response *cronHTTPError
	switch {
	case errors.Is(err, domain.ErrNotFound):
		response = cronFailure(http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, domain.ErrInvalidArgument):
		response = cronBadRequest(err.Error())
	case errors.Is(err, domain.ErrConflict):
		response = cronFailure(http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, domain.ErrUnprocessable):
		response = cronFailure(http.StatusUnprocessableEntity, "unprocessable_entity", err.Error())
	default:
		response = cronFailure(http.StatusServiceUnavailable, "cron_unavailable", domain.ErrUnavailable.Error())
	}
	var detail *domain.OperationError
	if errors.As(err, &detail) {
		if detail.Reason != "" {
			response.body.Reason.SetTo(detail.Reason)
		}
		if detail.BlockingRunID != "" {
			response.body.BlockingRunID.SetTo(detail.BlockingRunID)
		}
	}
	return response
}
