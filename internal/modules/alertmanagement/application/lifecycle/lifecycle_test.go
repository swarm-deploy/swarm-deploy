package lifecycle_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/application/lifecycle"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/application/subscriber"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestLifecycleFailureThresholdAndPartialReset(t *testing.T) {
	ctx := t.Context()
	db := testutil.OpenSQLite(t)
	store := repository.NewSQLStore(db)
	bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
	require.NoError(t, dispatcher.SubscribeMany(bus, []events.TypeName{events.TypeNameAlertOpened, events.TypeNameAlertResolved},
		"test-alert-transitions", subscriber.NewTransactionalSubscriber(store, subscriber.NewSubscriber(store,
			lifecycle.NewLifecycle(store, &dispatcher.NopDispatcher{}, noAlertRecipientsForResource), &config.Config{}))))
	lc := lifecycle.NewLifecycle(store, bus, noAlertRecipientsForResource)
	fingerprint := domain.SyncFailedFingerprint("app")
	alert := domain.Alert{
		Fingerprint: fingerprint, Kind: domain.AlertKindSyncFailed, ResourceType: domain.ResourceTypeStack, ResourceID: "app",
	}
	for i := range 2 {
		alert.LatestEventID = fmt.Sprintf("partial-failure-%d", i+1)
		require.NoError(t, lc.Apply(ctx, []domain.AlertAction{domain.NewRecordFailureAction(alert, 3, true)}, time.Time{}))
	}
	missing, err := store.Find(ctx, domain.FindFilter{Status: domain.AlertStatusOpen, Fingerprint: fingerprint})
	require.NoError(t, err)
	require.Nil(t, missing)

	// A recovery clears a partial streak even when there is no incident to resolve.
	require.NoError(t, lc.Apply(ctx, []domain.AlertAction{
		domain.NewResetFailureStreakAction(fingerprint),
		domain.NewResolveAction(fingerprint, "partial-recovery", domain.ResolutionReasonRecovered, "recovered"),
	}, time.Time{}))
	assert.Zero(t, alertSignalCount(t, db, "AlertResolved"))

	for i := range 3 {
		alert.LatestEventID = fmt.Sprintf("failure-%d", i+1)
		require.NoError(t, lc.Apply(ctx, []domain.AlertAction{domain.NewRecordFailureAction(alert, 3, true)}, time.Time{}))
		if i < 2 {
			missing, findErr := store.Find(ctx, domain.FindFilter{Status: domain.AlertStatusOpen, Fingerprint: fingerprint})
			require.NoError(t, findErr)
			require.Nil(t, missing)
			assert.Zero(t, alertSignalCount(t, db, "AlertOpened"))
		}
	}
	opened, err := store.Find(ctx, domain.FindFilter{Status: domain.AlertStatusOpen, Fingerprint: fingerprint})
	require.NoError(t, err)
	require.NotNil(t, opened)
	assert.EqualValues(t, 3, opened.Occurrences)
	assert.Equal(t, "failure-3", opened.OpenEventID)
	assert.Equal(t, 1, alertSignalCount(t, db, "AlertOpened"))
}

func TestLifecycleUpdatesOpenIncidentAndAccumulatesDistinctFindings(t *testing.T) {
	ctx := t.Context()
	db := testutil.OpenSQLite(t)
	store := repository.NewSQLStore(db)
	bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
	require.NoError(t, dispatcher.SubscribeMany(bus, []events.TypeName{events.TypeNameAlertOpened, events.TypeNameAlertResolved},
		"test-alert-transitions", subscriber.NewTransactionalSubscriber(store, subscriber.NewSubscriber(store,
			lifecycle.NewLifecycle(store, &dispatcher.NopDispatcher{}, noAlertRecipientsForResource), &config.Config{}))))
	lc := lifecycle.NewLifecycle(store, bus, noAlertRecipientsForResource)
	start := time.Date(2026, time.November, 7, 10, 0, 0, 0, time.FixedZone("MSK", 3*60*60))
	now := start
	fingerprint := domain.SyncFailedFingerprint("app")
	initialFinding := domain.Finding{Code: faults.CodeImageNotFound, Summary: "No such image: api:1"}
	failure := domain.NewRecordFailureAction(domain.Alert{
		Fingerprint: fingerprint, Kind: domain.AlertKindSyncFailed, ResourceType: domain.ResourceTypeStack, ResourceID: "app",
		Message: "useful detail", LatestEventID: "failure",
	}, 1, true, initialFinding)
	require.NoError(t, lc.Apply(ctx, []domain.AlertAction{failure}, now))
	opened, err := store.Find(ctx, domain.FindFilter{Status: domain.AlertStatusOpen, Fingerprint: fingerprint})
	require.NoError(t, err)
	require.NotNil(t, opened)
	assert.EqualValues(t, 1, opened.Occurrences)

	// An omitted fingerprint must never resolve the only open incident.
	require.NoError(t, lc.Apply(ctx, []domain.AlertAction{
		domain.NewResolveAction("", "unrelated", domain.ResolutionReasonRecovered, "recovered"),
	}, now))
	assert.Zero(t, alertSignalCount(t, db, "AlertResolved"))

	now = start.Add(time.Minute)
	repeat := *opened
	repeat.DeploymentID, repeat.LatestEventID = "new-deployment", "repeat"
	failure = domain.NewRecordFailureAction(repeat, 3, true, initialFinding,
		domain.Finding{Code: faults.CodeImageNotFound, Summary: "No such image: api:2"},
		domain.Finding{Code: faults.CodeImageNotFound},
	)
	require.NoError(t, lc.Apply(ctx, []domain.AlertAction{failure}, now))
	updated, err := store.Find(ctx, domain.FindFilter{Status: domain.AlertStatusOpen, Fingerprint: fingerprint})
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, opened.ID, updated.ID)
	assert.True(t, opened.OpenedAt.Equal(updated.OpenedAt))
	assert.Equal(t, opened.OpenEventID, updated.OpenEventID)
	assert.EqualValues(t, 2, updated.Occurrences, "an open incident updates before the new threshold is met")
	assert.Equal(t, "useful detail", updated.Message)
	assert.Equal(t, "new-deployment", updated.DeploymentID)
	assert.Equal(t, "repeat", updated.LatestEventID)
	assert.Equal(t, []domain.Finding{
		{Code: faults.CodeImageNotFound, Summary: "No such image: api:1", DetectedAt: start.UTC()},
		{Code: faults.CodeImageNotFound, Summary: "No such image: api:2", DetectedAt: now.UTC()},
		{Code: faults.CodeImageNotFound, DetectedAt: now.UTC()},
	}, updated.Findings)
	assert.True(t, failure.Findings[0].DetectedAt.IsZero(), "applying actions must preserve their templates")
	assert.Equal(t, 1, alertSignalCount(t, db, "AlertOpened"))

	now = start.Add(2 * time.Minute)
	resolution := domain.AlertResolution{Reason: domain.ResolutionReasonRecovered, Message: "recovered", EventID: "success"}
	require.NoError(t, lc.Apply(ctx, []domain.AlertAction{
		domain.NewResolveAction(fingerprint, resolution.EventID, resolution.Reason, resolution.Message),
	}, now))
	resolved, err := store.Find(ctx, domain.FindFilter{ID: opened.ID})
	require.NoError(t, err)
	require.NotNil(t, resolved)
	assert.Equal(t, domain.AlertStatusResolved, resolved.Status)
	assert.Equal(t, &resolution, resolved.Resolution)
	assert.Equal(t, updated.LatestEventID, resolved.LatestEventID)
	assert.Equal(t, updated.Findings, resolved.Findings)
	assert.Equal(t, 1, alertSignalCount(t, db, "AlertResolved"))
}

func TestLifecycleSkipsStreaksForNodeAndDrift(t *testing.T) {
	db := testutil.OpenSQLite(t)
	store := repository.NewSQLStore(db)
	lc := lifecycle.NewLifecycle(store, &dispatcher.NopDispatcher{}, noAlertRecipientsForResource)
	for _, alert := range []domain.Alert{
		{Fingerprint: domain.NodeDisconnectedFingerprint("worker"), Kind: domain.AlertKindNodeDisconnected,
			ResourceType: domain.ResourceTypeNode, ResourceID: "worker", LatestEventID: "node"},
		{Fingerprint: domain.ServiceDriftFingerprint("app", "api"), Kind: domain.AlertKindServiceDrift,
			ResourceType: domain.ResourceTypeService, ResourceID: "app/api", LatestEventID: "drift"},
	} {
		require.NoError(t, lc.Apply(t.Context(), []domain.AlertAction{domain.NewRecordFailureAction(alert, 1, false)}, time.Time{}))
		opened, err := store.Find(t.Context(), domain.FindFilter{Status: domain.AlertStatusOpen, Fingerprint: alert.Fingerprint})
		require.NoError(t, err)
		require.NotNil(t, opened)
		assert.EqualValues(t, 1, opened.Occurrences)
	}
	var streaks int
	require.NoError(t, db.Get(t.Context(), &streaks, "SELECT count(*) FROM alert_failure_streaks"))
	assert.Zero(t, streaks)
}

func TestLifecycleRejectsInvalidActions(t *testing.T) {
	db := testutil.OpenSQLite(t)
	store := repository.NewSQLStore(db)
	lc := lifecycle.NewLifecycle(store, &dispatcher.NopDispatcher{}, noAlertRecipientsForResource)
	fingerprint := domain.SyncFailedFingerprint("app")
	for _, tc := range []struct {
		name   string
		action domain.AlertAction
		err    string
	}{
		{"threshold without streak", domain.NewRecordFailureAction(
			domain.Alert{Fingerprint: fingerprint, LatestEventID: "failure"}, 3, false,
		), "requires tracking the failure streak"},
		{"failure without event ID", domain.NewRecordFailureAction(
			domain.Alert{Fingerprint: fingerprint}, 1, true,
		), "missing failure event ID"},
		{"resolve without resolution", domain.AlertAction{
			Kind: domain.AlertActionResolve, Alert: domain.Alert{Fingerprint: fingerprint},
		}, "missing resolution for alert"},
		{"resolve without event ID", domain.NewResolveAction(
			fingerprint, "", domain.ResolutionReasonRecovered, "recovered",
		), "missing resolution event ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.ErrorContains(t, lc.Apply(t.Context(), []domain.AlertAction{tc.action}, time.Time{}), tc.err)
		})
	}
	var streaks int
	require.NoError(t, db.Get(t.Context(), &streaks, "SELECT count(*) FROM alert_failure_streaks"))
	assert.Zero(t, streaks)
}

func noAlertRecipientsForResource(domain.AlertKind, string) []events.AlertRecipient { return nil }

func alertSignalCount(t *testing.T, db storage.Database, kind string) int {
	t.Helper()
	var count int
	require.NoError(t, db.Get(context.Background(), &count, "SELECT count(*) FROM outbox_events WHERE event_type=?", kind))
	return count
}
