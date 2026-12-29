package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestRestartSwarmServiceHTTP(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		restartError error
		inspectError error
		eventError   error
		status       int
		code         string
		message      string
		standalone   bool
		job          bool
	}{
		{name: "success", status: 204},
		{name: "standalone", status: 204, standalone: true},
		{name: "replicated job", status: 204, job: true},
		{name: "replicated job conflict", code: "service_update_conflict", restartError: swarm.ErrServiceConflict, status: 409, message: "service changed while restarting; refresh and retry", job: true},
		{name: "publication failure", status: 204, eventError: errors.New("outbox unavailable")},
		{name: "global", code: "service_mode_unsupported", restartError: swarm.ErrServiceModeUnsupported, status: 400, message: "only replicated services and replicated jobs can be restarted"},
		{name: "missing", code: "service_not_found", inspectError: fmt.Errorf("%w: private Docker diagnostic", swarm.ErrServiceNotFound), status: 404, message: "service not found"},
		{name: "zero replicas", code: "service_zero_replicas", restartError: swarm.ErrServiceZeroReplicas, status: 409, message: "cannot restart a service with zero configured replicas"},
		{name: "version conflict", code: "service_update_conflict", restartError: fmt.Errorf("%w: private Docker diagnostic", swarm.ErrServiceUpdateConflict), status: 409, message: "service changed while restarting; refresh and retry"},
		{name: "docker failure", code: "internal_error", restartError: errors.New("private Docker diagnostic"), status: 500, message: "unable to restart service"},
		{name: "restoration failure", code: "service_restart_restore_failed", restartError: fmt.Errorf("%w to 3: %w", swarm.ErrServiceReplicaRestore, swarm.ErrServiceUpdateConflict), status: 409,
			message: "failed to restore replicas after scaling to zero, check the service replica count"},
		{name: "docker unavailable", code: "docker_unavailable", inspectError: swarm.NewDockerUnavailableError(errors.New("private Docker diagnostic")), status: 503, message: "Docker API is unavailable"},
		{name: "inspect failure", code: "internal_error", inspectError: errors.New("private Docker diagnostic"), status: 500, message: "unable to restart service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			manager := swarm.NewMockServiceManager(ctrl)
			publisher := dispatcher.NewMockDispatcher(ctrl)
			stack, fullName := "infra", "infra_api"
			if tc.standalone {
				stack, fullName = "", "api"
			}
			mode := dockerswarm.ServiceMode{}
			if tc.job {
				mode.ReplicatedJob = &dockerswarm.ReplicatedJob{}
			}
			manager.EXPECT().Inspect(gomock.Any(), "service-id").Return(dockerswarm.Service{ID: "service-id", Spec: dockerswarm.ServiceSpec{Annotations: dockerswarm.Annotations{Name: fullName, Labels: map[string]string{"com.docker.stack.namespace": stack}}, Mode: mode}}, tc.inspectError)
			if tc.inspectError == nil {
				if tc.job {
					manager.EXPECT().RerunJob(gomock.Any(), swarm.NewServiceIDReference("service-id")).Return(tc.restartError)
				} else {
					manager.EXPECT().Restart(gomock.Any(), swarm.NewServiceIDReference("service-id")).Return(uint64(3), tc.restartError)
				}
				if tc.restartError == nil {
					publisher.EXPECT().Publish(gomock.Any(), &events.ServiceRestarted{StackName: stack, ServiceName: "api"}).Return(tc.eventError)
				}
			}
			h := &handler{serviceInspector: manager, eventDispatcher: publisher}
			server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
			require.NoError(t, err)
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/swarm/services/service-id/restart", nil))
			assert.Equal(t, tc.status, recorder.Code, recorder.Body.String())
			if tc.status == 204 {
				assert.Empty(t, recorder.Body.String())
			} else {
				assert.JSONEq(t, fmt.Sprintf(`{"error_code":%q,"error_message":%q}`, tc.code, tc.message), recorder.Body.String())
			}
		})
	}
}
