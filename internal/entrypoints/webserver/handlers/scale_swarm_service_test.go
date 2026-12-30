package handlers

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestScaleSwarmService(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		replicas   uint64
		stack      string
		eventError error
	}{
		{name: "scale up", replicas: 5, stack: "infra"},
		{name: "scale down", replicas: 1, stack: "infra"},
		{name: "scale to zero", replicas: 0, stack: "infra"},
		{name: "no-op", replicas: 3, stack: "infra"},
		{name: "standalone", replicas: 4},
		{name: "event failure after accepted update", replicas: 5, stack: "infra", eventError: errors.New("outbox unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			manager := swarm.NewMockServiceManager(ctrl)
			publisher := dispatcher.NewMockDispatcher(ctrl)
			manager.EXPECT().ScaleByID(gomock.Any(), "service-id", tc.replicas).
				Return(swarm.ServiceScaleResult{Stack: tc.stack, Service: "api", PreviousReplicas: 3}, nil)
			if tc.replicas > 3 {
				publisher.EXPECT().Publish(gomock.Any(), &events.ServiceReplicasIncreased{
					StackName: tc.stack, ServiceName: "api", PreviousReplicas: 3, CurrentReplicas: tc.replicas,
				}).Return(tc.eventError)
			} else if tc.replicas < 3 {
				publisher.EXPECT().Publish(gomock.Any(), &events.ServiceReplicasDecreased{
					StackName: tc.stack, ServiceName: "api", PreviousReplicas: 3, CurrentReplicas: tc.replicas,
				}).Return(tc.eventError)
			}
			h := &handler{serviceInspector: manager, eventDispatcher: publisher}
			_, err := h.ScaleSwarmService(t.Context(), &generated.ScaleSwarmServiceRequest{Replicas: int64(tc.replicas)},
				generated.ScaleSwarmServiceParams{ServiceID: "service-id"})
			require.NoError(t, err)
		})
	}
}

func TestScaleSwarmServiceErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		replicas    int64
		dockerError error
		status      int
		code        string
		message     string
	}{
		{name: "negative", replicas: -1, status: 400, code: "invalid_argument"},
		{name: "unsupported mode", replicas: 2, dockerError: swarm.ErrServiceModeUnsupported, status: 400, code: "service_mode_unsupported", message: "only replicated"},
		{name: "not found", replicas: 2, dockerError: swarm.ErrServiceNotFound, status: 404, code: "service_not_found", message: "service not found"},
		{name: "conflict", replicas: 2, dockerError: swarm.ErrServiceUpdateConflict, status: 409, code: "service_update_conflict", message: "refresh and retry"},
		{name: "docker error", replicas: 2, dockerError: errors.New("Docker unavailable"), status: 500, code: "internal_error", message: "unable to scale service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			manager := swarm.NewMockServiceManager(ctrl)
			publisher := dispatcher.NewMockDispatcher(ctrl)
			if tc.dockerError != nil {
				manager.EXPECT().ScaleByID(gomock.Any(), "service-id", uint64(2)).Return(swarm.ServiceScaleResult{}, tc.dockerError)
			}
			h := &handler{serviceInspector: manager, eventDispatcher: publisher}
			req := generated.ScaleSwarmServiceRequest{Replicas: tc.replicas}
			_, err := h.ScaleSwarmService(t.Context(), &req, generated.ScaleSwarmServiceParams{ServiceID: "service-id"})
			assertHTTPStatusError(t, err, tc.status)
			failure := h.NewError(t.Context(), err).Response
			assert.Equal(t, tc.code, failure.ErrorCode)
			assert.NotEmpty(t, failure.ErrorMessage)
			if tc.message != "" {
				assert.Contains(t, failure.ErrorMessage, tc.message)
			}
		})
	}
}
