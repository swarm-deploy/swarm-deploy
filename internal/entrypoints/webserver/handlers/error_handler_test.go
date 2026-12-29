package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestHTTPErrorKeepsDiagnosticsPrivate(t *testing.T) {
	t.Parallel()
	cause := faults.NewSafeError("private diagnostic", true, faults.CodeImageNotFound, "private summary")
	failure := httpresponse.WithCode(http.StatusConflict, "conflict", "conflicting operation", cause)
	wrapped := fmt.Errorf("private wrapper: %w", failure)
	var coded faults.Coded
	require.ErrorAs(t, wrapped, &coded)
	assert.Equal(t, faults.CodeImageNotFound, coded.FaultCode())
	assert.ErrorIs(t, wrapped, cause)
	for _, tc := range []struct {
		name   string
		err    error
		status int
		body   string
	}{
		{"explicit", wrapped, 409, `{"error_code":"conflict","error_message":"conflicting operation"}`},
		{"unmapped diagnostic", cause, 500, `{"error_code":"internal_error","error_message":"Internal Server Error"}`},
		{"joined diagnostics", errors.Join(errors.New("private"), cause), 500,
			`{"error_code":"internal_error","error_message":"Internal Server Error"}`},
		{"wrapped pause", pauseHTTPError(fmt.Errorf("private: %w", syncpause.ErrServiceNotManaged)), 404,
			`{"error_code":"service_not_managed","error_message":"service is not managed by GitOps"}`},
		{"external secret", externalSecretCreateError(status.Error(codes.AlreadyExists, "private payload")), 409,
			`{"error_code":"secret_already_exists","error_message":"secret already exists"}`},
		{"provider outage", secretManagerSyncError(status.Error(codes.Unavailable, "private endpoint")), 503,
			`{"error_code":"secret_manager_unavailable","error_message":"secret manager is unavailable"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			HandleHTTPError(t.Context(), rec, httptest.NewRequest(http.MethodGet, "/", nil), tc.err)
			assert.Equal(t, tc.status, rec.Code)
			assert.JSONEq(t, tc.body, rec.Body.String())
		})
	}
}
