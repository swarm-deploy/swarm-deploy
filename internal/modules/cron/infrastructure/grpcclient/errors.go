package grpcclient

import (
	"strings"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
)

func translateError(err error) error {
	failure := status.Convert(err)
	result := &domain.OperationError{Message: failure.Message()}
	for _, detail := range failure.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.GetDomain() == "swarm_deploy.croncontroller.v1" {
			result.Reason = info.GetReason()
			result.BlockingRunID = info.GetMetadata()["blocking_run_id"]
			break
		}
	}

	switch failure.Code() { //nolint:exhaustive // Other RPC failures leave the controller result unavailable.
	case codes.NotFound:
		result.Kind = domain.ErrNotFound
	case codes.InvalidArgument:
		result.Kind = domain.ErrInvalidArgument
	case codes.Aborted, codes.AlreadyExists:
		result.Kind = domain.ErrConflict
	case codes.FailedPrecondition:
		result.Kind = failedPrecondition(result, failure.Message())
	default:
		result.Kind = domain.ErrUnavailable
		result.Message = domain.ErrUnavailable.Error()
	}
	return result
}

func failedPrecondition(failure *domain.OperationError, message string) error {
	if failure.BlockingRunID != "" {
		return domain.ErrConflict
	}
	reason := failure.Reason
	if reason == "" {
		reason = message
	}
	switch strings.ToLower(reason) {
	case "invalid_schedule", "unsupported_service_mode", "unsupported_replicas",
		"restart_policy_must_be_none", "automatic_rollback_unsupported", "schedule_removed":
		return domain.ErrUnprocessable
	default:
		return domain.ErrConflict
	}
}
