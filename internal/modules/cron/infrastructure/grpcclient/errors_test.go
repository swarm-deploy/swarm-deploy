package grpcclient

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
)

func TestTranslateError(t *testing.T) {
	for _, tt := range []struct {
		code            codes.Code
		reason, blocker string
		want            error
	}{
		{codes.Unavailable, "", "", domain.ErrUnavailable},
		{codes.DeadlineExceeded, "", "", domain.ErrUnavailable},
		{codes.NotFound, "", "", domain.ErrNotFound},
		{codes.InvalidArgument, "", "", domain.ErrInvalidArgument},
		{codes.AlreadyExists, "IDEMPOTENCY_CONFLICT", "", domain.ErrConflict},
		{codes.Aborted, "STALE_PREVIEW", "", domain.ErrConflict},
		{codes.FailedPrecondition, "PREVIOUS_UNCERTAIN", "run-1", domain.ErrConflict},
		{codes.FailedPrecondition, "RESTART_POLICY_MUST_BE_NONE", "", domain.ErrUnprocessable},
		{codes.FailedPrecondition, "AUTOMATIC_ROLLBACK_UNSUPPORTED", "", domain.ErrUnprocessable},
		{codes.FailedPrecondition, "INVALID_RERUN", "", domain.ErrConflict},
	} {
		t.Run(tt.code.String()+"/"+tt.reason, func(t *testing.T) {
			failure := status.New(tt.code, "upstream message")
			if tt.reason != "" {
				var err error
				failure, err = failure.WithDetails(&errdetails.ErrorInfo{
					Domain: "swarm_deploy.croncontroller.v1", Reason: tt.reason, Metadata: map[string]string{"blocking_run_id": tt.blocker},
				})
				require.NoError(t, err)
			}
			translated := translateError(failure.Err())
			require.ErrorIs(t, translated, tt.want)
			var operation *domain.OperationError
			require.ErrorAs(t, translated, &operation)
			require.Equal(t, tt.reason, operation.Reason)
			require.Equal(t, tt.blocker, operation.BlockingRunID)
		})
	}
}
