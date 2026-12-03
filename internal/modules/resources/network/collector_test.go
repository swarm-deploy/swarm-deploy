package network

import (
	"context"
	"errors"
	"testing"
	"time"

	dockernetwork "github.com/docker/docker/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestCollectorRefreshListsInspectsAndSavesCompleteSnapshot(t *testing.T) {
	ctrl := gomock.NewController(t)
	manager := swarm.NewMockNetworkManager(ctrl)
	repository := NewMockRepository(ctrl)
	collector := NewCollector(manager, repository, swarm.EventSubscription[swarm.NetworkEvent]{})

	manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).
		Return([]swarm.Network{{ID: "network-1"}, {ID: "network-2"}}, nil)
	inspectOptions := dockernetwork.InspectOptions{Verbose: true, Scope: "swarm"}
	manager.EXPECT().Get(gomock.Any(), "network-1", inspectOptions).
		Return(swarm.Network{ID: "network-1", Name: "app_backend", Scope: "swarm"}, nil)
	manager.EXPECT().Get(gomock.Any(), "network-2", inspectOptions).
		Return(swarm.Network{ID: "network-2", Name: "infra_default", Scope: "swarm"}, nil)
	repository.EXPECT().ReplaceSnapshot(gomock.Any(), []Info{
		{ID: "network-1", Name: "app_backend", Scope: "swarm", IPAM: []IPAMConfig{}, Services: []ServiceEndpoint{}, Peers: []Peer{}},
		{ID: "network-2", Name: "infra_default", Scope: "swarm", IPAM: []IPAMConfig{}, Services: []ServiceEndpoint{}, Peers: []Peer{}},
	}).Return(nil)

	require.NoError(t, collector.refresh(t.Context()))
}

func TestCollectorRefreshDoesNotPublishPartialSnapshot(t *testing.T) {
	ctrl := gomock.NewController(t)
	manager := swarm.NewMockNetworkManager(ctrl)
	repository := NewMockRepository(ctrl)
	collector := NewCollector(manager, repository, swarm.EventSubscription[swarm.NetworkEvent]{})

	manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).
		Return([]swarm.Network{{ID: "network-1"}, {ID: "network-2"}}, nil)
	inspectOptions := dockernetwork.InspectOptions{Verbose: true, Scope: "swarm"}
	manager.EXPECT().Get(gomock.Any(), "network-1", inspectOptions).
		Return(swarm.Network{ID: "network-1", Name: "app_backend"}, nil)
	manager.EXPECT().Get(gomock.Any(), "network-2", inspectOptions).
		Return(swarm.Network{}, errors.New("Docker unavailable"))

	err := collector.refresh(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "inspect Docker network")
	// No ReplaceSnapshot expectation: the previously persisted snapshot remains untouched.
}

func TestCollectorCoalescesNetworkEvents(t *testing.T) {
	ctrl := gomock.NewController(t)
	manager := swarm.NewMockNetworkManager(ctrl)
	repository := NewMockRepository(ctrl)
	events := make(chan swarm.NetworkEvent, 8)
	resync := make(chan swarm.ResyncEvent, 1)
	collector := NewCollector(manager, repository, swarm.EventSubscription[swarm.NetworkEvent]{Events: events, Resync: resync})
	collector.debounceDelay = 10 * time.Millisecond

	manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).
		Return([]swarm.Network{}, nil).Times(2)
	refreshed := make(chan struct{}, 2)
	repository.EXPECT().ReplaceSnapshot(gomock.Any(), []Info{}).DoAndReturn(func(context.Context, []Info) error {
		refreshed <- struct{}{}
		return nil
	}).Times(2)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- collector.Run(ctx) }()
	requireSignal(t, refreshed)
	for _, action := range []swarm.EventAction{"create", "connect", "disconnect", "destroy"} {
		events <- swarm.NetworkEvent{NetworkID: "network-1", Action: action}
	}
	requireSignal(t, refreshed)
	cancel()
	require.NoError(t, <-done)
}

func TestCollectorRefreshesAgainWhenEventArrivesDuringRefresh(t *testing.T) {
	ctrl := gomock.NewController(t)
	manager := swarm.NewMockNetworkManager(ctrl)
	repository := NewMockRepository(ctrl)
	events := make(chan swarm.NetworkEvent, 2)
	resync := make(chan swarm.ResyncEvent, 1)
	collector := NewCollector(manager, repository, swarm.EventSubscription[swarm.NetworkEvent]{Events: events, Resync: resync})
	collector.debounceDelay = 5 * time.Millisecond

	initial := manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).Return([]swarm.Network{}, nil)
	refreshStarted := make(chan struct{})
	releaseRefresh := make(chan struct{})
	during := manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).
		DoAndReturn(func(context.Context, swarm.ListNetworksFilter) ([]swarm.Network, error) {
			close(refreshStarted)
			<-releaseRefresh
			return []swarm.Network{}, nil
		}).After(initial)
	manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).
		Return([]swarm.Network{}, nil).After(during)
	saved := make(chan struct{}, 3)
	repository.EXPECT().ReplaceSnapshot(gomock.Any(), []Info{}).
		DoAndReturn(func(context.Context, []Info) error { saved <- struct{}{}; return nil }).Times(3)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- collector.Run(ctx) }()
	requireSignal(t, saved)
	events <- swarm.NetworkEvent{NetworkID: "network-1", Action: "connect"}
	requireSignal(t, refreshStarted)
	events <- swarm.NetworkEvent{NetworkID: "network-1", Action: "disconnect"}
	close(releaseRefresh)
	requireSignal(t, saved)
	requireSignal(t, saved)
	cancel()
	require.NoError(t, <-done)
}

func TestCollectorRefreshesAfterEveryResyncReason(t *testing.T) {
	for _, reason := range []swarm.ResyncReason{
		swarm.ResyncReasonConnected, swarm.ResyncReasonReconnect, swarm.ResyncReasonOverflow,
	} {
		t.Run(string(reason), func(t *testing.T) {
			ctrl := gomock.NewController(t)
			manager := swarm.NewMockNetworkManager(ctrl)
			repository := NewMockRepository(ctrl)
			events := make(chan swarm.NetworkEvent, 1)
			resync := make(chan swarm.ResyncEvent, 1)
			collector := NewCollector(manager, repository,
				swarm.EventSubscription[swarm.NetworkEvent]{Events: events, Resync: resync})

			manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).
				Return([]swarm.Network{}, nil).Times(2)
			refreshed := make(chan struct{}, 2)
			repository.EXPECT().ReplaceSnapshot(gomock.Any(), []Info{}).
				DoAndReturn(func(context.Context, []Info) error { refreshed <- struct{}{}; return nil }).Times(2)

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- collector.Run(ctx) }()
			requireSignal(t, refreshed)
			resync <- swarm.ResyncEvent{Reason: reason}
			requireSignal(t, refreshed)
			cancel()
			require.NoError(t, <-done)
		})
	}
}

func TestCollectorRetriesFailedRefreshAndStopsOnCancellation(t *testing.T) {
	ctrl := gomock.NewController(t)
	manager := swarm.NewMockNetworkManager(ctrl)
	repository := NewMockRepository(ctrl)
	events := make(chan swarm.NetworkEvent)
	resync := make(chan swarm.ResyncEvent)
	collector := NewCollector(manager, repository, swarm.EventSubscription[swarm.NetworkEvent]{Events: events, Resync: resync})
	collector.retryDelay = 5 * time.Millisecond
	collector.maxRetryDelay = 10 * time.Millisecond

	first := manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).
		Return(nil, errors.New("Docker unavailable"))
	manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).
		Return([]swarm.Network{}, nil).After(first)
	refreshed := make(chan struct{}, 1)
	repository.EXPECT().ReplaceSnapshot(gomock.Any(), []Info{}).
		DoAndReturn(func(context.Context, []Info) error { close(refreshed); return nil })

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- collector.Run(ctx) }()
	requireSignal(t, refreshed)
	cancel()
	require.NoError(t, <-done)
}

func requireSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for collector refresh")
	}
}
