package main

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	nodejournalv1 "github.com/swarm-deploy/node-journal/pkg/grpc-api/nodejournal/v1"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type memoryJournalServer struct {
	nodejournalv1.UnimplementedJournalWriteServiceServer
	nodejournalv1.UnimplementedJournalReadServiceServer

	mu     sync.Mutex
	events []*nodejournalv1.Event
}

func (s *memoryJournalServer) AppendEvents(
	_ context.Context,
	req *nodejournalv1.AppendEventsRequest,
) (*nodejournalv1.AppendEventsResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, incoming := range req.GetEvents() {
		s.events = append(s.events, &nodejournalv1.Event{
			Id:         incoming.GetSourceEventId(),
			ProducerId: req.GetProducer().GetId(),
			NodeId:     req.GetProducer().GetNodeId(),
			ReceivedAt: timestamppb.Now(),
			Event:      incoming,
			Severity:   nodejournalv1.Severity_SEVERITY_INFO,
		})
	}
	return &nodejournalv1.AppendEventsResponse{}, nil
}

func (s *memoryJournalServer) SearchEvents(
	_ context.Context,
	req *nodejournalv1.SearchEventsRequest,
) (*nodejournalv1.SearchEventsResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	nodeFilter := make(map[string]struct{}, len(req.GetNodeIds()))
	for _, id := range req.GetNodeIds() {
		nodeFilter[id] = struct{}{}
	}
	var matched []*nodejournalv1.Event
	from := req.GetFrom().AsTime()
	to := req.GetTo().AsTime()
	for _, ev := range s.events {
		if _, ok := nodeFilter[ev.GetNodeId()]; len(nodeFilter) > 0 && !ok {
			continue
		}
		at := ev.GetEvent().GetOccurredAt().AsTime()
		if at.Before(from) || at.After(to) {
			continue
		}
		matched = append(matched, ev)
	}
	return &nodejournalv1.SearchEventsResponse{Events: matched}, nil
}

func TestSeedAndCleanupAlertsPreservesUnrelatedAlerts(t *testing.T) {
	dataDir := t.TempDir()
	db, err := storage.OpenSQLite(t.Context(), dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	store := alertrepository.NewSQLStore(db)
	unrelatedAt := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	require.NoError(t, store.Create(t.Context(), alertdomain.Alert{
		ID: "alert-unrelated", Fingerprint: "sync_failed:stack:testenv-init",
		Kind: alertdomain.AlertKindSyncFailed, ResourceType: alertdomain.ResourceTypeStack,
		ResourceID: "testenv-init", Status: alertdomain.AlertStatusOpen,
		Title: "Init failed", Message: "exit 42", Occurrences: 1,
		OpenedAt: unrelatedAt, UpdatedAt: unrelatedAt,
	}))

	opened := time.Date(2026, 12, 10, 6, 51, 59, 0, time.UTC)
	recovered := opened.Add(recoveryDelay)
	require.NoError(t, seedAlerts(t.Context(), db, opened, recovered))
	// Re-seeding is idempotent.
	require.NoError(t, seedAlerts(t.Context(), db, opened, recovered))

	resolved, err := store.List(t.Context(), alertdomain.ListFilter{
		Kind:   alertdomain.AlertKindNodeDisconnected,
		Status: alertdomain.AlertStatusResolved,
		Limit:  20,
	})
	require.NoError(t, err)
	require.Len(t, resolved, 3)
	for _, item := range resolved {
		assert.Equal(t, alertdomain.ResourceTypeNode, item.ResourceType)
		assert.Empty(t, item.DeploymentID)
		assert.True(t, item.OpenedAt.Equal(opened))
		require.NotNil(t, item.ResolvedAt)
		assert.True(t, item.ResolvedAt.Equal(recovered))
		require.NotNil(t, item.Resolution)
		assert.Equal(t, alertdomain.ResolutionReasonRecovered, item.Resolution.Reason)
	}

	require.NoError(t, cleanupAlerts(t.Context(), db))
	afterCleanup, err := store.List(t.Context(), alertdomain.ListFilter{
		Kind:   alertdomain.AlertKindNodeDisconnected,
		Status: alertdomain.AlertStatusResolved,
		Limit:  20,
	})
	require.NoError(t, err)
	assert.Empty(t, afterCleanup)

	unrelated, err := store.Find(t.Context(), alertdomain.FindFilter{ID: "alert-unrelated"})
	require.NoError(t, err)
	require.NotNil(t, unrelated)
	assert.Equal(t, "alert-unrelated", unrelated.ID)
}

func TestSeedJournalAppendsAndVerifiesThreeNodes(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	mem := &memoryJournalServer{}
	nodejournalv1.RegisterJournalWriteServiceServer(srv, mem)
	nodejournalv1.RegisterJournalReadServiceServer(srv, mem)
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })

	opened := time.Date(2026, 12, 10, 6, 51, 59, 0, time.UTC)
	recovered := opened.Add(recoveryDelay)
	writer := nodejournalv1.NewJournalWriteServiceClient(conn)
	reader := nodejournalv1.NewJournalReadServiceClient(conn)

	require.NoError(t, seedJournal(t.Context(), writer, reader, opened, recovered))
	require.Len(t, mem.events, 12)
}

func TestMessengerFixtureUsesObservedExitTimeAndCleansUpOnlyItsAlert(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	opened := time.Date(2026, 12, 15, 18, 9, 6, 123456789, time.UTC)
	require.NoError(t, seedAlerts(t.Context(), db, opened, opened.Add(recoveryDelay)))
	store := alertrepository.NewSQLStore(db)
	for _, at := range []time.Time{opened, opened.Add(time.Minute)} {
		evidence, seedErr := seedMessenger(t.Context(), db, at.Format(time.RFC3339Nano))
		require.NoError(t, seedErr)
		require.Equal(t, []string{messengerAlertID}, evidence.AlertIDs)
		item, getErr := store.Find(t.Context(), alertdomain.FindFilter{ID: messengerAlertID})
		require.NoError(t, getErr)
		require.NotNil(t, item)
		assert.Equal(t, alertdomain.AlertKindMessengerUnavailable, item.Kind)
		assert.Equal(t, alertdomain.ResourceTypeMessenger, item.ResourceType)
		assert.Equal(t, "telegram", item.ResourceID)
		assert.Equal(t, "connection_failed", item.ErrorCode)
		assert.Empty(t, item.DeploymentID)
		assert.True(t, at.Equal(item.OpenedAt))
		require.NotNil(t, item.ResolvedAt)
		assert.Equal(t, time.Second, item.ResolvedAt.Sub(item.OpenedAt))
	}
	require.NoError(t, deleteAlerts(t.Context(), db, messengerAlertID))
	missing, err := store.Find(t.Context(), alertdomain.FindFilter{ID: messengerAlertID})
	require.NoError(t, err)
	require.Nil(t, missing)
	retained, err := store.Find(t.Context(), alertdomain.FindFilter{ID: fixtureNodes[0].alertID})
	require.NoError(t, err)
	require.NotNil(t, retained)
}
