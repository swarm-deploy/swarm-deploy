package collector

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestSnapshotRollsBackWhenPublicationFails(t *testing.T) {
	ctx := context.Background()
	previous := []swarm.Node{{ID: "known", Status: "ready"}}
	c, inspector, publisher, store := newCollectorForTest(t, previous)
	inspector.EXPECT().List(gomock.Any()).Return([]swarm.Node{{ID: "known", Status: "down"}}, nil)
	publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(errors.New("SQL failed"))
	require.Error(t, c.handleEvent(ctx, swarm.NodeEvent{Action: swarm.EventActionUpdate, NodeID: "known"}))
	actual, err := store.ReadAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, snapshotNodes(previous), actual)
}

func TestCreateForKnownNodeDoesNotRepublishJoined(t *testing.T) {
	ctx := context.Background()
	previous := []swarm.Node{{ID: "known", Status: "ready"}}
	c, inspector, publisher, store := newCollectorForTest(t, previous)
	require.NoError(t, store.ReplaceSnapshot(ctx, nil)) // disappear without forgetting membership
	publisher.EXPECT().Publish(gomock.Any(), gomock.AssignableToTypeOf(&events.NodeConnected{})).Return(nil)
	inspector.EXPECT().List(gomock.Any()).Return(previous, nil)
	require.NoError(t, c.handleEvent(ctx, swarm.NodeEvent{Action: swarm.EventActionCreate, NodeID: "known"}))
	actual, err := store.ReadAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, snapshotNodes(previous), actual)
}

func TestCollectorRefreshPersistsAllNodeFields(t *testing.T) {
	collector, inspector, publisher, store := newCollectorForTest(t, nil)
	inspector.EXPECT().List(gomock.Any()).Return([]swarm.Node{{
		ID: "manager-1", Hostname: "manager", Status: "ready", Availability: "active",
		ManagerStatus: swarm.NodeManagerStatusLeader, EngineVersion: "28.3.0", Addr: "10.0.0.1",
		CPUNano: 8_000_000_000, MemoryBytes: 34_359_738_368, Labels: map[string]string{"zone": "east"},
		Role: "manager", PlatformOS: "linux", PlatformArchitecture: "amd64",
		EngineLabels: map[string]string{"engine": "value"},
	}}, nil)
	publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Times(0)

	require.NoError(t, collector.refresh(t.Context()))
	assert.Equal(t, []domain.Node{{
		ID: "manager-1", Hostname: "manager", Status: "ready", Availability: "active",
		ManagerStatus: domain.ManagerStatusLeader, EngineVersion: "28.3.0", Addr: "10.0.0.1",
		CPUNano: 8_000_000_000, MemoryBytes: 34_359_738_368, Labels: map[string]string{"zone": "east"},
	}}, readNodes(t, store))
}
