package subscriber

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/application/lifecycle"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/codec"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	eventbus "github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestAlertLifecyclePublishesOnlyTransitions(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	repo := repository.NewSQLStore(db)
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, bus, func(domain.AlertKind, string) []events.AlertRecipient { return nil }), &config.Config{}))
	require.NoError(t, bus.Subscribe(events.TypeNameAlertOpened, "test-open", subscriber))
	require.NoError(t, bus.Subscribe(events.TypeNameAlertResolved, "test-resolve", subscriber))
	at := time.Now().UTC()
	failure := func(id string, offset time.Duration) events.Envelope {
		return events.Envelope{ID: id, OccurredAt: at.Add(offset), Event: &events.DeployFailed{
			DeployEvent: events.DeployEvent{StackName: "app"}, Error: errors.New("safe failure"),
		}}
	}
	require.NoError(t, subscriber.Handle(t.Context(), failure("failed-1", 0)))
	require.NoError(t, subscriber.Handle(t.Context(), failure("failed-1", 0)))
	require.NoError(t, subscriber.Handle(t.Context(), failure("failed-2", time.Second)))
	assert.Equal(t, 1, alertSignalCount(t, db, "AlertOpened"))
	assert.Zero(t, alertSignalCount(t, db, "AlertResolved"))
	require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{ID: "success", OccurredAt: at.Add(2 * time.Second),
		Event: &events.DeploySuccess{DeployEvent: events.DeployEvent{StackName: "app"}}}))
	assert.Equal(t, 1, alertSignalCount(t, db, "AlertResolved"))
	require.NoError(t, subscriber.Handle(t.Context(), failure("failed-3", 3*time.Second)))
	assert.Equal(t, 2, alertSignalCount(t, db, "AlertOpened"))
	alerts, err := repo.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 2)
	assert.NotEqual(t, alerts[0].ID, alerts[1].ID, "reopening must create a new lifecycle")
	assert.False(t, events.TypeNameAlertOpened.Valid())
	assert.False(t, events.TypeNameAlertResolved.Valid())
}

func TestMessengerHealthLifecycleRunsThroughEventBus(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	repo := repository.NewSQLStore(db)
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, bus, func(domain.AlertKind, string) []events.AlertRecipient { return nil }), &config.Config{}))
	require.NoError(t, dispatcher.SubscribeMany(bus, []events.TypeName{
		events.TypeNameMessengerUnavailable, events.TypeNameMessengerAvailable,
		events.TypeNameMessengerMisconfigured, events.TypeNameMessengerDeliverySucceeded,
	}, "alert-management", subscriber))
	require.NoError(t, bus.Publish(t.Context(), &events.MessengerUnavailable{
		ResourceID: "telegram", ErrorCode: "connection_failed", Description: "Messenger connection failed",
	}))
	handled, err := bus.ProcessNext(t.Context())
	require.NoError(t, err)
	assert.True(t, handled)
	alerts, err := repo.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertStatusOpen, alerts[0].Status)
}

func TestServiceDriftEventsDriveAlertLifecycleThroughOutbox(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	repo := repository.NewSQLStore(db)
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, bus, func(domain.AlertKind, string) []events.AlertRecipient { return nil }), &config.Config{}))
	for _, typ := range []events.TypeName{
		events.TypeNameServiceMissed, events.TypeNameServiceDrifted, events.TypeNameServiceDriftFixed,
		events.TypeNameServiceRemovedFromDesired,
	} {
		require.NoError(t, bus.Subscribe(typ, "alert-management", subscriber))
	}

	require.NoError(t, bus.Publish(t.Context(), &events.ServiceDrifted{
		StackName: "payments", ServiceName: "api", Commit: "one", Reason: "replicas differ",
	}))
	processOutboxUntilIdle(t, bus)
	open, err := repo.List(t.Context(), domain.ListFilter{Status: domain.AlertStatusOpen})
	require.NoError(t, err)
	require.Len(t, open, 1)

	require.NoError(t, bus.Publish(t.Context(), &events.ServiceDriftFixed{
		StackName: "payments", ServiceName: "api", Commit: "two",
	}))
	processOutboxUntilIdle(t, bus)

	alerts, err := repo.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
}

func processOutboxUntilIdle(t *testing.T, bus *eventbus.OutboxDispatcher) {
	t.Helper()
	for {
		processed, err := bus.ProcessNext(t.Context())
		require.NoError(t, err)
		if !processed {
			return
		}
	}
}

func TestAlertLifecyclePublicationRollback(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	publisher := dispatcher.NewMockDispatcher(gomock.NewController(t))
	publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(assert.AnError)
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, publisher, func(domain.AlertKind, string) []events.AlertRecipient { return nil }), &config.Config{}))
	err = subscriber.Handle(t.Context(), events.Envelope{ID: "failed", OccurredAt: time.Now().UTC(),
		Event: &events.DeployFailed{DeployEvent: events.DeployEvent{StackName: "app"}}})
	require.ErrorIs(t, err, assert.AnError)
	alerts, err := repo.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	assert.Empty(t, alerts)
	var projections int
	require.NoError(t, db.Get(t.Context(), &projections, "SELECT count(*) FROM projection_versions WHERE projection='alerts'"))
	assert.Zero(t, projections)
}

func TestAlertResolutionPublicationRollback(t *testing.T) {
	ctx := t.Context()
	db := testutil.OpenSQLite(t)
	repo := repository.NewSQLStore(db)
	at := time.Now().UTC()
	oldestID := "history-000"
	for i := range domain.MaxStoredResolvedAlerts {
		id := fmt.Sprintf("history-%03d", i)
		resolvedAt := at.Add(time.Duration(i-domain.MaxStoredResolvedAlerts) * time.Second)
		require.NoError(t, repo.Create(ctx, domain.Alert{
			ID: id, Fingerprint: domain.SyncFailedFingerprint(id), Kind: domain.AlertKindSyncFailed,
			ResourceType: domain.ResourceTypeStack, ResourceID: id, Status: domain.AlertStatusResolved,
			OpenedAt: resolvedAt.Add(-time.Hour), UpdatedAt: resolvedAt, ResolvedAt: &resolvedAt,
		}))
	}
	publisher := dispatcher.NewMockDispatcher(gomock.NewController(t))
	publisher.EXPECT().Publish(gomock.Any(), gomock.AssignableToTypeOf(&events.AlertOpened{})).Return(nil)
	publisher.EXPECT().Publish(gomock.Any(), gomock.AssignableToTypeOf(&events.AlertResolved{})).
		DoAndReturn(func(ctx context.Context, event events.Event) error {
			missing, err := repo.Find(ctx, domain.FindFilter{ID: oldestID})
			require.NoError(t, err)
			assert.Nil(t, missing, "history is pruned inside the publication transaction")
			resolved, err := repo.Find(ctx, domain.FindFilter{ID: event.(*events.AlertResolved).Alert.ID})
			require.NoError(t, err)
			require.NotNil(t, resolved)
			assert.Equal(t, domain.AlertStatusResolved, resolved.Status)
			return assert.AnError
		})
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, publisher, func(domain.AlertKind, string) []events.AlertRecipient { return nil }), &config.Config{}))
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "failed", OccurredAt: at,
		Event: &events.DeployFailed{DeployEvent: events.DeployEvent{StackName: "app"}},
	}))
	open, err := repo.Find(ctx, domain.FindFilter{
		Status: domain.AlertStatusOpen, Fingerprint: domain.SyncFailedFingerprint("app"),
	})
	require.NoError(t, err)
	require.NotNil(t, open)
	err = subscriber.Handle(ctx, events.Envelope{
		ID: "success", OccurredAt: at.Add(time.Second),
		Event: &events.DeploySuccess{DeployEvent: events.DeployEvent{StackName: "app"}},
	})
	require.ErrorIs(t, err, assert.AnError)
	alert, err := repo.Find(ctx, domain.FindFilter{ID: open.ID})
	require.NoError(t, err)
	require.NotNil(t, alert)
	assert.Equal(t, open, alert)
	oldest, err := repo.Find(ctx, domain.FindFilter{ID: oldestID})
	require.NoError(t, err)
	require.NotNil(t, oldest)
	assert.Equal(t, domain.AlertStatusResolved, oldest.Status)
}

func alertSignalCount(t *testing.T, db storage.Database, kind events.TypeName) int {
	t.Helper()
	var count int
	require.NoError(t, db.Get(context.Background(), &count, "SELECT count(*) FROM outbox_events WHERE event_type=?", kind))
	return count
}

func openedSnapshot(t *testing.T, db storage.Database) events.AlertSnapshot {
	t.Helper()
	var payload string
	require.NoError(t, db.Get(t.Context(), &payload, "SELECT payload FROM outbox_events WHERE event_type=?", events.TypeNameAlertOpened))
	event, err := codec.Decode(events.TypeNameAlertOpened, codec.Version, []byte(payload))
	require.NoError(t, err)
	opened, ok := event.(*events.AlertOpened)
	require.True(t, ok)
	return opened.Alert
}
