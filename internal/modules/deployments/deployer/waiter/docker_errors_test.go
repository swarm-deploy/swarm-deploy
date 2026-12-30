package waiter

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestServiceWaiterRetriesNormalizedDockerUnavailability(t *testing.T) {
	unavailable := swarm.NewDockerUnavailableError(errors.New("Docker unavailable"))
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testReplicatedService("api", "api-id", 0, serviceWaitTestTime, "busybox:1.36")
	gomock.InOrder(
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return(nil, unavailable),
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil),
	)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(nil, nil)
	_, err := NewServiceWaiter(manager, nil, time.Millisecond, time.Second).Wait(t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"},
	})
	require.NoError(t, err)
	assert.True(t, isTransientDockerAPIError(unavailable))
}
