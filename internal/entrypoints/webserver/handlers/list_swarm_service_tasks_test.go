package handlers

import (
	"context"
	"encoding/json/v2"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clusterrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/infrastructure/repository"
	"go.uber.org/mock/gomock"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestHandlerListSwarmServiceTasks_MapsNodeHostnameAndSortsTasksByCreatedAt(t *testing.T) {
	t.Parallel()

	nodeStore := clusterrepository.NewNodeRepository(testutil.OpenSQLite(t))
	require.NoError(t, nodeStore.ReplaceSnapshot(t.Context(), []clusterdomain.Node{
		{
			ID:       "node-1",
			Hostname: "worker-1",
		},
	}))

	ctrl := gomock.NewController(t)
	serviceInspector := swarm.NewMockServiceManager(ctrl)
	h := &handler{
		serviceInspector: serviceInspector,
		nodes:            nodeStore,
	}

	serviceInspector.EXPECT().
		ListTasks(gomock.Any(), swarm.NewServiceReference("payments", "api").Name()).
		Return([]swarm.ServiceTask{
			{
				ID:           "task-oldest",
				Node:         "node-1",
				Slot:         2,
				DesiredState: swarm.TaskStateRunning,
				ContainerID:  "container-oldest",
				CreatedAt:    time.Date(2026, time.May, 29, 9, 0, 0, 0, time.UTC),
				UpdatedAt:    time.Date(2026, time.May, 29, 9, 1, 0, 0, time.UTC),
				CurrentState: swarm.TaskStateRunning,
			},
			{
				ID:           "task-newest",
				Node:         "node-1",
				CreatedAt:    time.Date(2026, time.May, 29, 11, 0, 0, 0, time.UTC),
				CurrentState: swarm.TaskStateRunning,
			},
			{
				ID:           "task-middle",
				Node:         "node-1",
				CreatedAt:    time.Date(2026, time.May, 29, 10, 0, 0, 0, time.UTC),
				CurrentState: swarm.TaskStateRunning,
			},
			{
				ID:           "task-stale-failed",
				Node:         "node-1",
				CreatedAt:    time.Date(2026, time.May, 29, 12, 0, 0, 0, time.UTC),
				UpdatedAt:    time.Now().Add(-13 * time.Hour),
				CurrentState: swarm.TaskStateFailed,
			},
			{
				ID:           "task-recent-shutdown",
				Node:         "node-1",
				CreatedAt:    time.Date(2026, time.May, 29, 13, 0, 0, 0, time.UTC),
				UpdatedAt:    time.Now(),
				CurrentState: swarm.TaskStateShutdown,
			},
		}, nil)

	resp, err := h.ListSwarmServiceTasks(context.Background(), generated.ListSwarmServiceTasksParams{
		ServiceIDOrName: "payments_api",
	})
	require.NoError(t, err)
	require.Len(t, resp.Tasks, 3)
	assert.Equal(t, []string{"task-newest", "task-middle", "task-oldest"}, []string{
		resp.Tasks[0].ID,
		resp.Tasks[1].ID,
		resp.Tasks[2].ID,
	})

	nodeName, ok := resp.Tasks[0].NodeName.Get()
	require.True(t, ok)
	assert.Equal(t, "worker-1", nodeName)
	assert.Equal(t, "node-1", resp.Tasks[0].Node)
	assert.Equal(t, int64(2), resp.Tasks[2].Slot)
	assert.Equal(t, "running", resp.Tasks[2].DesiredState)
	assert.Equal(t, "container-oldest", resp.Tasks[2].ContainerID)
	createdAt, ok := resp.Tasks[0].CreatedAt.Get()
	require.True(t, ok)
	assert.Equal(t, time.Date(2026, time.May, 29, 11, 0, 0, 0, time.UTC), createdAt)
	updatedAt, ok := resp.Tasks[2].UpdatedAt.Get()
	require.True(t, ok)
	assert.Equal(t, time.Date(2026, time.May, 29, 9, 1, 0, 0, time.UTC), updatedAt)
	payload, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.NotContains(t, string(payload), "environment")
}

func TestHandlerListSwarmServiceTasks_LeavesNodeNameEmptyIfNodeIsUnknown(t *testing.T) {
	t.Parallel()

	nodeStore := clusterrepository.NewNodeRepository(testutil.OpenSQLite(t))
	require.NoError(t, nodeStore.ReplaceSnapshot(t.Context(), []clusterdomain.Node{
		{
			ID:       "node-2",
			Hostname: "worker-2",
		},
	}))

	ctrl := gomock.NewController(t)
	serviceInspector := swarm.NewMockServiceManager(ctrl)
	h := &handler{
		serviceInspector: serviceInspector,
		nodes:            nodeStore,
	}

	serviceInspector.EXPECT().
		ListTasks(gomock.Any(), swarm.NewServiceReference("payments", "api").Name()).
		Return([]swarm.ServiceTask{
			{
				ID:           "task-1",
				Node:         "node-1",
				CurrentState: swarm.TaskStateRunning,
			},
		}, nil)

	resp, err := h.ListSwarmServiceTasks(context.Background(), generated.ListSwarmServiceTasksParams{
		ServiceIDOrName: "payments_api",
	})
	require.NoError(t, err)
	require.Len(t, resp.Tasks, 1)

	_, ok := resp.Tasks[0].NodeName.Get()
	assert.False(t, ok)
	assert.Equal(t, "node-1", resp.Tasks[0].Node)
}

func TestFilterServiceRealtimeTasks(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.September, 21, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-staleTerminalTaskAge)

	tests := []struct {
		name     string
		tasks    []swarm.ServiceTask
		expected []swarm.ServiceTask
	}{
		{
			name: "removes shutdown tasks regardless of update time",
			tasks: []swarm.ServiceTask{
				{ID: "old", CurrentState: swarm.TaskStateShutdown, UpdatedAt: cutoff.Add(-time.Second)},
				{ID: "recent", CurrentState: swarm.TaskStateShutdown, UpdatedAt: cutoff.Add(time.Hour)},
			},
			expected: []swarm.ServiceTask{},
		},
		{
			name: "removes stale failed and rejected tasks",
			tasks: []swarm.ServiceTask{
				{ID: "failed", CurrentState: swarm.TaskStateFailed, UpdatedAt: cutoff.Add(-time.Hour)},
				{ID: "rejected", CurrentState: swarm.TaskStateRejected, UpdatedAt: cutoff.Add(-24 * time.Hour)},
			},
			expected: []swarm.ServiceTask{},
		},
		{
			name: "keeps recent and boundary terminal tasks",
			tasks: []swarm.ServiceTask{
				{ID: "recent", CurrentState: swarm.TaskStateFailed, UpdatedAt: cutoff.Add(time.Second)},
				{ID: "boundary", CurrentState: swarm.TaskStateRejected, UpdatedAt: cutoff},
			},
			expected: []swarm.ServiceTask{
				{ID: "recent", CurrentState: swarm.TaskStateFailed, UpdatedAt: cutoff.Add(time.Second)},
				{ID: "boundary", CurrentState: swarm.TaskStateRejected, UpdatedAt: cutoff},
			},
		},
		{
			name: "keeps stale non-terminal tasks",
			tasks: []swarm.ServiceTask{
				{ID: "running", CurrentState: swarm.TaskStateRunning, UpdatedAt: cutoff.Add(-time.Hour)},
				{ID: "complete", CurrentState: swarm.TaskStateComplete, UpdatedAt: cutoff.Add(-time.Hour)},
			},
			expected: []swarm.ServiceTask{
				{ID: "running", CurrentState: swarm.TaskStateRunning, UpdatedAt: cutoff.Add(-time.Hour)},
				{ID: "complete", CurrentState: swarm.TaskStateComplete, UpdatedAt: cutoff.Add(-time.Hour)},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual := filterServiceRealtimeTasks(tt.tasks, cutoff)

			assert.Equal(t, tt.expected, actual)
		})
	}
}

func TestHandlerListSwarmServiceTasks_NotFound(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	serviceInspector := swarm.NewMockServiceManager(ctrl)
	h := &handler{
		serviceInspector: serviceInspector,
	}

	serviceInspector.EXPECT().
		ListTasks(gomock.Any(), swarm.NewServiceReference("payments", "api").Name()).
		Return(nil, swarm.ErrServiceNotFound)

	_, err := h.ListSwarmServiceTasks(context.Background(), generated.ListSwarmServiceTasksParams{
		ServiceIDOrName: "payments_api",
	})
	require.Error(t, err)

	var statusErr *statusError
	require.True(t, errors.As(err, &statusErr))
	assert.Equal(t, 404, statusErr.StatusCode())
}

func TestHandlerListSwarmServiceTasks_DockerError(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	serviceInspector := swarm.NewMockServiceManager(ctrl)
	h := &handler{serviceInspector: serviceInspector}
	serviceInspector.EXPECT().ListTasks(gomock.Any(), "payments_api").Return(nil, assert.AnError)

	_, err := h.ListSwarmServiceTasks(context.Background(), generated.ListSwarmServiceTasksParams{
		ServiceIDOrName: "payments_api",
	})
	require.Error(t, err)

	var statusErr *statusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, 500, statusErr.StatusCode())
}
