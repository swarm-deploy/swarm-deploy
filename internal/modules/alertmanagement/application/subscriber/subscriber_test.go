package subscriber

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/application/lifecycle"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func noAlertRecipientsForResource(domain.AlertKind, string) []events.AlertRecipient { return nil }

func newTestSubscriber(store domain.Store) *Subscriber {
	return NewSubscriber(store, lifecycle.NewLifecycle(store, &dispatcher.NopDispatcher{}, noAlertRecipientsForResource), &config.Config{})
}

func TestSubscriberDeploymentLifecycle(t *testing.T) {
	ctx := context.Background()
	db := testutil.OpenSQLite(t)
	store := repository.NewSQLStore(db)

	bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
	subscriber := NewSubscriber(store, lifecycle.NewLifecycle(store, bus, noAlertRecipientsForResource), &config.Config{})
	require.NoError(t, bus.Subscribe(events.TypeNameAlertOpened, "test-open", subscriber))
	now := time.Date(2026, 9, 22, 10, 0, 0, 0, time.UTC)

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "success-0", OccurredAt: now, Event: &events.DeploySuccess{DeployEvent: events.DeployEvent{StackName: "api"}},
	}), "success without alert")
	alerts, err := store.List(ctx, domain.ListFilter{})
	require.NoError(t, err, "list empty alerts")
	assert.Empty(t, alerts, "success must be a no-op")

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "failure-1", OccurredAt: now.Add(time.Minute), Event: &events.DeployFailed{
		DeployEvent: events.DeployEvent{DeploymentID: "deployment-1", StackName: "api", Commit: "sha"},
		Error:       errors.New("image missing"), ErrorCode: "apply_failed", Stage: "apply",
	}}), "first failure")
	alerts, err = store.List(ctx, domain.ListFilter{})
	require.NoError(t, err, "list open alerts")
	require.Len(t, alerts, 1, "one incident should be created")
	firstID := alerts[0].ID
	openedAt := alerts[0].OpenedAt
	assert.Equal(t, domain.AlertStatusOpen, alerts[0].Status, "alert should be open")
	assert.Equal(t, domain.AlertKindSyncFailed, alerts[0].Kind)
	assert.Equal(t, "sync_failed:stack:api", alerts[0].Fingerprint)
	assert.Equal(t, uint64(1), alerts[0].Occurrences, "first occurrence")
	assert.Equal(t, "image missing", alerts[0].Message, "failure detail")
	assert.Equal(t, "apply", alerts[0].FailureStage)
	assert.Equal(t, "apply_failed", alerts[0].ErrorCode)
	assert.Equal(t, "deployment-1", alerts[0].DeploymentID)
	assert.Equal(t, "sha", alerts[0].Commit)
	assert.Equal(t, "deployment-1", openedSnapshot(t, db).DeploymentID)
	assert.Equal(t, alerts[0].OpenEventID, alerts[0].LatestEventID, "first event references")
	assert.Equal(t, "failure-1", alerts[0].OpenEventID, "triggering event id")

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "failure-2", OccurredAt: now.Add(2 * time.Minute), Event: &events.DeployFailed{
		DeployEvent: events.DeployEvent{StackName: "api"},
		Error:       errors.New("registry unavailable"),
	}}), "repeated failure")
	alerts, err = store.List(ctx, domain.ListFilter{Status: domain.AlertStatusOpen})
	require.NoError(t, err, "list updated alert")
	require.Len(t, alerts, 1, "failure should update the incident")
	assert.Equal(t, firstID, alerts[0].ID, "incident id should be stable")
	assert.Equal(t, openedAt, alerts[0].OpenedAt, "repeated failures must preserve the opening time")
	assert.Equal(t, uint64(2), alerts[0].Occurrences, "occurrences should increment")
	assert.Equal(t, "registry unavailable", alerts[0].Message, "latest failure should replace the message")
	assert.Empty(t, alerts[0].DeploymentID, "the new failure has no deployment ID")
	assert.NotEqual(t, alerts[0].OpenEventID, alerts[0].LatestEventID, "latest event should advance")
	assert.Equal(t, "failure-2", alerts[0].LatestEventID, "latest event reference")

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "success-1", OccurredAt: now.Add(3 * time.Minute), Event: &events.DeploySuccess{
		DeployEvent: events.DeployEvent{StackName: "api"},
	}}), "recovery")
	resolved, err := store.List(ctx, domain.ListFilter{Status: domain.AlertStatusResolved})
	require.NoError(t, err, "list resolved alerts")
	require.Len(t, resolved, 1, "incident should be resolved")
	assert.Equal(t, openedAt, resolved[0].OpenedAt, "closing an incident must preserve the opening time")
	assert.Equal(t, domain.ResolutionReasonRecovered, resolved[0].Resolution.Reason, "resolution reason")
	assert.Equal(t, "Synchronization completed successfully", resolved[0].Resolution.Message, "resolution message")
	assert.Equal(t, "success-1", resolved[0].Resolution.EventID, "recovery event reference")

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "failure-3", OccurredAt: now.Add(4 * time.Minute), Event: &events.DeployFailed{
		DeployEvent: events.DeployEvent{StackName: "api"}, Error: errors.New("timeout"),
	}}), "later failure")
	open, err := store.List(ctx, domain.ListFilter{Status: domain.AlertStatusOpen})
	require.NoError(t, err, "list reopened problem")
	require.Len(t, open, 1, "new incident should be open")
	assert.NotEqual(t, firstID, open[0].ID, "new incident should have a new id")
	assert.Equal(t, resolved[0].Fingerprint, open[0].Fingerprint, "problem fingerprint should be stable")

}

func TestSubscriberMessengerAlertLifecycle(t *testing.T) {
	ctx := t.Context()
	store := repository.NewSQLStore(testutil.OpenSQLite(t))
	subscriber := newTestSubscriber(store)

	for _, event := range []events.Event{
		&events.MessengerUnavailable{ResourceID: "telegram", ErrorCode: "dns_error",
			Description: "Messenger DNS lookup failed"},
		&events.MessengerUnavailable{ResourceID: "telegram", ErrorCode: "timeout",
			Description: "Messenger connection timed out"},
	} {
		require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: event.Type().String(), Event: event}))
	}
	open, err := store.List(ctx, domain.ListFilter{Status: domain.AlertStatusOpen})
	require.NoError(t, err)
	require.Len(t, open, 1)
	assert.Equal(t, domain.AlertKindMessengerUnavailable, open[0].Kind)
	assert.Equal(t, domain.ResourceTypeMessenger, open[0].ResourceType)
	assert.Equal(t, "telegram", open[0].ResourceID)
	assert.Equal(t, "messenger_unavailable:telegram", open[0].Fingerprint)
	assert.EqualValues(t, 2, open[0].Occurrences)
	assert.Equal(t, "timeout", open[0].ErrorCode)

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "available",
		Event: &events.MessengerAvailable{ResourceID: "telegram"}}))
	resolved, err := store.List(ctx, domain.ListFilter{Status: domain.AlertStatusResolved})
	require.NoError(t, err)
	require.Len(t, resolved, 1)
	require.NotNil(t, resolved[0].Resolution)
	assert.Equal(t, domain.ResolutionReasonRecovered, resolved[0].Resolution.Reason)
}

func TestSubscriberMessengerMisconfigurationIsChannelSpecific(t *testing.T) {
	ctx := t.Context()
	store := repository.NewSQLStore(testutil.OpenSQLite(t))
	subscriber := newTestSubscriber(store)

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "failed",
		Event: &events.MessengerMisconfigured{ResourceID: "telegram:production", ErrorCode: "chat_not_found",
			Description: "Messenger chat was not found"}}))
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "other-success",
		Event: &events.MessengerDeliverySucceeded{ResourceID: "telegram:staging"}}))
	open, err := store.List(ctx, domain.ListFilter{Status: domain.AlertStatusOpen})
	require.NoError(t, err)
	require.Len(t, open, 1)
	assert.Equal(t, "messenger_misconfigured:telegram:production", open[0].Fingerprint)

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "production-success",
		Event: &events.MessengerDeliverySucceeded{ResourceID: "telegram:production"}}))
	alerts, err := store.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
}

func TestSubscriberServiceDriftLifecycle(t *testing.T) {
	ctx := context.Background()
	store := repository.NewSQLStore(testutil.OpenSQLite(t))
	subscriber := newTestSubscriber(store)

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "repaired", Event: &events.ServiceMissed{
		StackName: "payments", ServiceName: "api", Commit: "one", Resolved: true,
	}}))
	alerts, err := store.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	assert.Empty(t, alerts, "same-reconciliation repair must not create a transient alert")

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "missing", Event: &events.ServiceMissed{
		StackName: "payments", ServiceName: "api", Commit: "two",
	}}))
	original, err := store.Find(ctx, domain.FindFilter{
		Status: domain.AlertStatusOpen, Fingerprint: domain.ServiceDriftFingerprint("payments", "api"),
	})
	require.NoError(t, err)
	require.NotNil(t, original)
	original.Title = "Existing incident title"
	require.NoError(t, store.Update(ctx, *original))
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "drifted-again", Event: &events.ServiceDrifted{
		StackName: "payments", ServiceName: "api", Commit: "three", Reason: "replica count differs",
	}}))
	alerts, err = store.List(ctx, domain.ListFilter{Status: domain.AlertStatusOpen})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertKindServiceDrift, alerts[0].Kind)
	assert.Equal(t, domain.ResourceTypeService, alerts[0].ResourceType)
	assert.Equal(t, "payments/api", alerts[0].ResourceID)
	assert.Equal(t, "service_drift:service:payments/api", alerts[0].Fingerprint)
	assert.Equal(t, uint64(2), alerts[0].Occurrences)
	assert.Equal(t, "replica count differs", alerts[0].Message)
	assert.Equal(t, "three", alerts[0].Commit)
	assert.Equal(t, original.Title, alerts[0].Title)

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "fixed", Event: &events.ServiceDriftFixed{
		StackName: "payments", ServiceName: "api", Commit: "four",
	}}))
	alerts, err = store.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
	assert.Equal(t, domain.ResolutionReasonRecovered, alerts[0].Resolution.Reason)
}

func TestSubscriberMasksDiagnosticsAndPreservesUsefulDetailOnGenericRepeat(t *testing.T) {
	ctx := context.Background()
	store := repository.NewSQLStore(testutil.OpenSQLite(t))
	subscriber := newTestSubscriber(store)
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "detailed", Event: &events.DeployFailed{
		DeployEvent: events.DeployEvent{DeploymentID: "one", StackName: "api"},
		Error:       errors.New("update service api: token=private-value image not found"), ErrorCode: "apply_failed", Stage: "apply",
	}}))
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "generic", Event: &events.DeployFailed{
		DeployEvent: events.DeployEvent{DeploymentID: "two", StackName: "api"},
		Error:       errors.New("apply_failed"), ErrorCode: "apply_failed", Stage: "apply",
	}}))
	alerts, err := store.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.EqualValues(t, 2, alerts[0].Occurrences)
	assert.Contains(t, alerts[0].Message, "image not found")
	assert.Contains(t, alerts[0].Message, "token=****")
	assert.NotContains(t, alerts[0].Message, "private-value")
	assert.Equal(t, "two", alerts[0].DeploymentID, "latest correlation should still advance")
}

func TestSubscriberConcurrentFailuresCreateOneOpenAlert(t *testing.T) {
	ctx := context.Background()
	store := repository.NewSQLStore(testutil.OpenSQLite(t))
	subscriber := newTestSubscriber(store)

	const workers = 20
	var wg sync.WaitGroup
	errorsChannel := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errorsChannel <- subscriber.Handle(ctx, events.Envelope{
				ID: "failure", Event: &events.DeployFailed{
					DeployEvent: events.DeployEvent{StackName: "api"}, Error: errors.New("failed"),
				},
			})
		}()
	}
	wg.Wait()
	close(errorsChannel)
	for handleErr := range errorsChannel {
		require.NoError(t, handleErr, "handle concurrent failure")
	}

	alerts, err := store.List(ctx, domain.ListFilter{Status: domain.AlertStatusOpen})
	require.NoError(t, err, "list alerts")
	require.Len(t, alerts, 1, "only one open incident is allowed")
	assert.Equal(t, uint64(workers), alerts[0].Occurrences, "all failures should be counted")
}

type temporaryError struct{ message string }

func (e temporaryError) Error() string   { return e.message }
func (e temporaryError) Temporary() bool { return true }

func TestSubscriberTemporaryFailureThresholdAndRecovery(t *testing.T) {
	ctx := t.Context()
	store := repository.NewSQLStore(testutil.OpenSQLite(t))
	subscriber := newTestSubscriber(store)
	stack := events.DeployEvent{StackName: "app"}
	fingerprint := domain.SyncFailedFingerprint(stack.StackName)
	failure := &events.DeployFailed{DeployEvent: stack, Error: temporaryError{message: "registry unavailable"}}
	success := &events.DeploySuccess{DeployEvent: stack}

	for _, event := range []events.Envelope{
		{ID: "partial-1", Event: failure},
		{ID: "partial-2", Event: failure},
		{ID: "partial-recovery", Event: success},
		{ID: "failure-1", Event: failure},
		{ID: "failure-2", Event: failure},
	} {
		require.NoError(t, subscriber.Handle(ctx, event))
		missing, err := store.Find(ctx, domain.FindFilter{Status: domain.AlertStatusOpen, Fingerprint: fingerprint})
		require.NoError(t, err)
		require.Nil(t, missing, event.ID)
	}
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "failure-3", Event: failure}))
	opened, err := store.Find(ctx, domain.FindFilter{Status: domain.AlertStatusOpen, Fingerprint: fingerprint})
	require.NoError(t, err)
	require.NotNil(t, opened)
	assert.EqualValues(t, 3, opened.Occurrences)
	assert.Equal(t, "failure-3", opened.OpenEventID)

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "failure-4", Event: failure}))
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "recovery", Event: success}))
	resolved, err := store.Find(ctx, domain.FindFilter{ID: opened.ID})
	require.NoError(t, err)
	require.NotNil(t, resolved)
	assert.Equal(t, domain.AlertStatusResolved, resolved.Status)
	assert.EqualValues(t, 4, resolved.Occurrences)
	assert.Equal(t, "failure-4", resolved.LatestEventID)
	require.NotNil(t, resolved.Resolution)
	assert.Equal(t, "recovery", resolved.Resolution.EventID)
}
