package network

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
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

func TestCollectorPeriodicallyRefreshesRemoteEndpoints(t *testing.T) {
	for _, busy := range []bool{false, true} {
		t.Run(map[bool]string{false: "without events", true: "during continuous events"}[busy], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				manager := swarm.NewMockNetworkManager(ctrl)
				repository := NewMockRepository(ctrl)
				events := make(chan swarm.NetworkEvent)
				resync := make(chan swarm.ResyncEvent)
				collector := NewCollector(manager, repository,
					swarm.EventSubscription[swarm.NetworkEvent]{Events: events, Resync: resync})
				initial := swarm.Network{ID: "network-1", Name: "backend", Scope: "swarm"}
				updated := initial
				updated.Services = map[string]dockernetwork.ServiceInfo{"app_api": {VIP: "10.0.0.10"}}
				updated.Peers = []dockernetwork.PeerInfo{{Name: "worker", IP: "192.0.2.2"}}
				manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).
					Return([]swarm.Network{initial}, nil).Times(2)
				options := dockernetwork.InspectOptions{Verbose: true, Scope: "swarm"}
				gomock.InOrder(
					manager.EXPECT().Get(gomock.Any(), initial.ID, options).Return(initial, nil),
					manager.EXPECT().Get(gomock.Any(), initial.ID, options).Return(updated, nil),
				)
				var snapshots [][]Info
				repository.EXPECT().ReplaceSnapshot(gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, snapshot []Info) error {
						snapshots = append(snapshots, snapshot)
						return nil
					}).Times(2)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() { done <- collector.Run(ctx) }()
				synctest.Wait()
				require.Len(t, snapshots, 1)
				if busy {
					// Events arrive faster than debounce, but must not postpone periodic collection.
					for elapsed := time.Duration(0); elapsed < defaultRefreshInterval; elapsed += 100 * time.Millisecond {
						events <- swarm.NetworkEvent{NetworkID: "another-network", Action: "connect"}
						synctest.Wait()
						time.Sleep(100 * time.Millisecond)
					}
				} else {
					time.Sleep(defaultRefreshInterval)
				}
				synctest.Wait()
				require.Len(t, snapshots, 2)
				require.Len(t, snapshots[1], 1)
				assert.Equal(t, []ServiceEndpoint{{Name: "app_api", VIP: "10.0.0.10"}}, snapshots[1][0].Services)
				assert.Equal(t, []Peer{{Name: "worker", IP: "192.0.2.2"}}, snapshots[1][0].Peers)
				cancel()
				require.NoError(t, <-done)
				// Cancellation must stop the periodic collector as well.
				time.Sleep(defaultRefreshInterval)
				synctest.Wait()
				assert.Len(t, snapshots, 2)
			})
		})
	}
}

func TestCollectorRetriesFailedPeriodicRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl := gomock.NewController(t)
		manager := swarm.NewMockNetworkManager(ctrl)
		repository := NewMockRepository(ctrl)
		collector := NewCollector(manager, repository, swarm.EventSubscription[swarm.NetworkEvent]{
			Events: make(chan swarm.NetworkEvent), Resync: make(chan swarm.ResyncEvent),
		})
		gomock.InOrder(
			manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).Return([]swarm.Network{}, nil),
			manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).Return(nil, errors.New("Docker unavailable")),
			manager.EXPECT().List(gomock.Any(), swarm.ListNetworksFilter{}).Return([]swarm.Network{}, nil),
		)
		saves := 0
		repository.EXPECT().ReplaceSnapshot(gomock.Any(), []Info{}).
			DoAndReturn(func(context.Context, []Info) error { saves++; return nil }).Times(2)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- collector.Run(ctx) }()
		synctest.Wait()
		require.Equal(t, 1, saves)
		time.Sleep(defaultRefreshInterval)
		synctest.Wait()
		assert.Equal(t, 1, saves, "failed periodic refresh must preserve the snapshot")
		time.Sleep(defaultRetryDelay)
		synctest.Wait()
		assert.Equal(t, 2, saves, "retry must recover before the next periodic refresh")
		cancel()
		require.NoError(t, <-done)
	})
}

func requireSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for collector refresh")
	}
}
