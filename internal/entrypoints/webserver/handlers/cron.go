package handlers

import (
	"context"
	"errors"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
)

func (h *handler) ListCronJobs(ctx context.Context) (generated.ListCronJobsRes, error) {
	if h.cron == nil {
		return nil, cronDisabled()
	}
	value, err := h.cron.ListJobs(ctx)
	if err != nil {
		return nil, cronOperationError(err)
	}
	response := cronListJobsResult(value)
	return &response, nil
}

func (h *handler) ListCronRuns(
	ctx context.Context,
	params generated.ListCronRunsParams,
) (generated.ListCronRunsRes, error) {
	if h.cron == nil {
		return nil, cronDisabled()
	}
	query := domain.ListRunsQuery{
		JobID: params.JobID.Value, StackName: params.StackName.Value, ServiceName: params.ServiceName.Value,
		Statuses: params.Status, TriggerSources: params.Source, From: cronPointer(params.From.Get),
		To: cronPointer(params.To.Get),
		ArtifactsQuery: domain.ArtifactsQuery{
			FieldName: cronPointer(params.FieldName.Get), FieldType: string(params.FieldType.Value),
			FieldValue: cronPointer(params.FieldValue.Get), PageSize: params.PageSize.Value, Cursor: params.Cursor.Value,
		},
	}
	if err := query.Validate(); err != nil {
		return nil, cronOperationError(err)
	}
	if query.From != nil && query.To != nil && query.From.After(*query.To) {
		return nil, cronBadRequest("from must not be later than to")
	}
	value, err := h.cron.ListRuns(ctx, query)
	if err != nil {
		return nil, cronOperationError(err)
	}
	response := cronListRunsResult(value)
	return &response, nil
}

func (h *handler) GetCronRun(ctx context.Context, params generated.GetCronRunParams) (generated.GetCronRunRes, error) {
	if h.cron == nil {
		return nil, cronDisabled()
	}
	value, err := h.cron.GetRun(ctx, params.RunID)
	if err != nil {
		return nil, cronOperationError(err)
	}
	response := cronRunDetails(value)
	return &response, nil
}

func (h *handler) ListCronRunArtifacts(
	ctx context.Context,
	params generated.ListCronRunArtifactsParams,
) (generated.ListCronRunArtifactsRes, error) {
	if h.cron == nil {
		return nil, cronDisabled()
	}
	query := domain.ArtifactsQuery{
		FieldName: cronPointer(params.FieldName.Get), FieldType: string(params.FieldType.Value),
		FieldValue: cronPointer(params.FieldValue.Get), PageSize: params.PageSize.Value, Cursor: params.Cursor.Value,
	}
	if err := query.Validate(); err != nil {
		return nil, cronOperationError(err)
	}
	value, err := h.cron.ListRunArtifacts(ctx, params.RunID, query)
	if err != nil {
		return nil, cronOperationError(err)
	}
	response := cronListArtifactsResult(value)
	return &response, nil
}

func (h *handler) GetCronTaskLogs(
	ctx context.Context,
	params generated.GetCronTaskLogsParams,
) (generated.GetCronTaskLogsRes, error) {
	if h.cron == nil {
		return nil, cronDisabled()
	}
	value, err := h.cron.GetTaskLogs(ctx, params.RunID, params.TaskID, params.Tail.Value)
	if err != nil {
		return nil, cronOperationError(err)
	}
	response := cronTaskLogs(value)
	return &response, nil
}

func (h *handler) GetCronLaunchPreview(
	ctx context.Context,
	params generated.GetCronLaunchPreviewParams,
) (generated.GetCronLaunchPreviewRes, error) {
	if h.cron == nil {
		return nil, cronDisabled()
	}
	value, err := h.cron.GetLaunchPreview(ctx, params.JobID, params.RerunOf.Value)
	if err != nil {
		return nil, cronOperationError(err)
	}
	response := cronLaunchPreview(value)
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

func cronPointer[T any](get func() (T, bool)) *T {
	value, ok := get()
	if !ok {
		return nil
	}
	return &value
}
