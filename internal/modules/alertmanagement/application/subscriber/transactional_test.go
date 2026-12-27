package subscriber

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/configstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/application/lifecycle"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/codec"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	eventbus "github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"go.uber.org/mock/gomock"
)

func newTestTransactionalSubscriber(store *repository.SQLStore) *TransactionalSubscriber {
	return NewTransactionalSubscriber(store, NewSubscriber(store,
		lifecycle.NewLifecycle(store, &dispatcher.NopDispatcher{}, func(domain.AlertKind, string) []events.AlertRecipient { return nil }), &config.Config{}))
}

func TestTransactionalSubscriberIdempotenceAndRollback(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	subscriber := newTestTransactionalSubscriber(repo)
	at := time.Now().UTC()
	event := events.Envelope{ID: "failed-1", OccurredAt: at,
		Event: &events.DeployFailed{DeployEvent: events.DeployEvent{StackName: "app"}, Error: assert.AnError}}
	require.ErrorIs(t, db.WithinTransaction(ctx, func(ctx context.Context) error {
		require.NoError(t, subscriber.Handle(ctx, event))
		return assert.AnError
	}), assert.AnError)
	for range 2 {
		require.NoError(t, subscriber.Handle(ctx, event))
	}
	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.EqualValues(t, 1, alerts[0].Occurrences)
	assert.True(t, alerts[0].OpenedAt.Equal(at), "opening time must come from the source event")
	assert.True(t, alerts[0].UpdatedAt.Equal(at), "update time must come from the source event")
	assert.Nil(t, alerts[0].Findings)
	event.ID = "failed-2"
	event.OccurredAt = at.Add(time.Second)
	require.NoError(t, subscriber.Handle(ctx, event))
	alerts, err = repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	assert.EqualValues(t, 2, alerts[0].Occurrences)
	assert.True(t, alerts[0].UpdatedAt.Equal(event.OccurredAt), "repeat time must come from the source event")
	recovered := events.Envelope{ID: "recovered", OccurredAt: at.Add(2 * time.Second),
		Event: &events.DeploySuccess{DeployEvent: events.DeployEvent{StackName: "app"}}}
	require.NoError(t, subscriber.Handle(ctx, recovered))
	// A late duplicate of an old failure must not reopen the resolved incident.
	require.NoError(t, subscriber.Handle(ctx, event))
	alerts, err = repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
	require.NotNil(t, alerts[0].ResolvedAt)
	assert.True(t, alerts[0].ResolvedAt.Equal(recovered.OccurredAt), "resolution time must come from the source event")
}

func TestTransactionalSubscriberAccumulatesTypedFindingsUntilResolution(t *testing.T) {
	ctx := t.Context()
	_, repo := openAlertStore(t)
	subscriber := newTestTransactionalSubscriber(repo)
	start := time.Date(2026, time.November, 7, 10, 0, 0, 0, time.UTC)
	stack := events.DeployEvent{StackName: "app"}
	imageMissing := func(taskID, image string) *events.DeployFailed {
		summary := "No such image: " + image
		diagnostic := "service failed to converge: task " + taskID + " rejected: " + summary + "\nTask logs unavailable"
		return &events.DeployFailed{DeployEvent: stack, ErrorCode: "convergence_failed",
			Error: faults.NewSafeError(diagnostic, false, faults.CodeImageNotFound, summary)}
	}

	wantFindings := []domain.Finding{
		{Code: faults.CodeImageNotFound, Summary: "No such image: api:1", DetectedAt: start},
		{Code: faults.CodeImageNotFound, Summary: "No such image: api:2", DetectedAt: start.Add(3 * time.Minute)},
		{Code: faults.CodeImageNotFound, Summary: "", DetectedAt: start.Add(4 * time.Minute)},
	}
	now := start
	var alertID string
	for i, step := range []struct {
		event events.Event
		count int
	}{
		{event: imageMissing("task-1", "api:1"), count: 1},
		{event: imageMissing("task-2", "api:1"), count: 1},
		{event: &events.DeployFailed{DeployEvent: stack, ErrorCode: "apply_failed",
			Error: errors.New("external network edge does not exist")}, count: 1},
		{event: imageMissing("task-3", "api:2"), count: 2},
		{event: &events.DeployPreparationFailed{StackName: "app", ErrorCode: "preparation_failed",
			Error: faults.NewSafeError("preparation diagnostic", false, faults.CodeImageNotFound, "")}, count: 3},
		{event: &events.DeploySuccess{DeployEvent: stack}, count: 3},
	} {
		now = start.Add(time.Duration(i) * time.Minute)
		require.NoError(t, subscriber.Handle(ctx, events.Envelope{
			ID: fmt.Sprintf("event-%d", i), OccurredAt: now, Event: step.event,
		}))
		alerts, err := repo.List(ctx, domain.ListFilter{})
		require.NoError(t, err)
		require.Len(t, alerts, 1)
		if i == 0 {
			alertID = alerts[0].ID
		}
		if failure, ok := step.event.(*events.DeployFailed); ok {
			assert.Equal(t, failure.Error.Error(), alerts[0].Message)
		}
		assert.Equal(t, alertID, alerts[0].ID)
		assert.Equal(t, wantFindings[:step.count], alerts[0].Findings)
	}
	alert, err := repo.Get(ctx, alertID)
	require.NoError(t, err)
	assert.Equal(t, domain.AlertStatusResolved, alert.Status)
	assert.Equal(t, wantFindings, alert.Findings)
}

func TestNodeAlertRecoveryIgnoresDelayedFailure(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	subscriber := newTestTransactionalSubscriber(repo)
	at := time.Now()
	disconnected := events.Envelope{ID: "001", OccurredAt: at, Event: &events.NodeDisconnected{NodeID: "worker"}}
	recovered := events.Envelope{ID: "003", OccurredAt: at.Add(time.Second), Event: &events.NodeConnected{NodeID: "worker"}}
	delayed := events.Envelope{ID: "002", OccurredAt: at.Add(time.Millisecond), Event: &events.NodeDisconnected{NodeID: "worker"}}
	for _, event := range []events.Envelope{disconnected, disconnected, recovered, delayed} {
		require.NoError(t, subscriber.Handle(ctx, event))
	}
	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.ResourceTypeNode, alerts[0].ResourceType)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
	assert.EqualValues(t, 1, alerts[0].Occurrences)
	var streaks int
	require.NoError(t, db.Get(ctx, &streaks, "SELECT count(*) FROM alert_failure_streaks"))
	assert.Zero(t, streaks)
}

func TestServiceDriftAlertRecoveryIgnoresRetriesAndDelayedDetection(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	subscriber := newTestTransactionalSubscriber(repo)
	at := time.Now().UTC()
	drifted := events.Envelope{ID: "001", OccurredAt: at, Event: &events.ServiceDrifted{
		StackName: "payments", ServiceName: "api", Commit: "one", Reason: "replicas differ",
	}}
	fixed := events.Envelope{ID: "003", OccurredAt: at.Add(time.Second), Event: &events.ServiceDriftFixed{
		StackName: "payments", ServiceName: "api", Commit: "two",
	}}
	delayed := events.Envelope{ID: "002", OccurredAt: at.Add(time.Millisecond), Event: &events.ServiceMissed{
		StackName: "payments", ServiceName: "api", Commit: "old",
	}}
	for _, event := range []events.Envelope{drifted, drifted, fixed, delayed} {
		require.NoError(t, subscriber.Handle(ctx, event))
	}
	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
	assert.Equal(t, uint64(1), alerts[0].Occurrences)
	var streaks int
	require.NoError(t, db.Get(ctx, &streaks, "SELECT count(*) FROM alert_failure_streaks"))
	assert.Zero(t, streaks)
}

func TestMessengerRecoverySurvivesRestartAndIgnoresDelayedFailure(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	at := time.Now().UTC()
	db, err := storage.OpenSQLite(ctx, dir)
	require.NoError(t, err)
	subscriber := newTestTransactionalSubscriber(repository.NewSQLStore(db))
	failure := events.Envelope{ID: "001", OccurredAt: at, Event: &events.MessengerUnavailable{
		ResourceID: "telegram", ErrorCode: "dns_error", Description: "Messenger DNS lookup failed",
	}}
	require.NoError(t, subscriber.Handle(ctx, failure))
	require.NoError(t, db.Close())

	db, err = storage.OpenSQLite(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := repository.NewSQLStore(db)
	subscriber = newTestTransactionalSubscriber(repo)
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{ID: "003", OccurredAt: at.Add(time.Second),
		Event: &events.MessengerAvailable{ResourceID: "telegram"}}))
	require.NoError(t, subscriber.Handle(ctx, failure))
	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
	assert.EqualValues(t, 1, alerts[0].Occurrences)
}

func TestPreparationAndInterruptedFailuresShareDeploymentAlertLifecycle(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	subscriber := newTestTransactionalSubscriber(repo)
	at := time.Now().UTC()
	for _, event := range []events.Envelope{
		{ID: "prepare-1", OccurredAt: at, Event: &events.DeployPreparationFailed{StackName: "app", ErrorCode: "preparation_failed"}},
		{ID: "prepare-2", OccurredAt: at.Add(time.Second), Event: &events.DeployPreparationFailed{StackName: "app", ErrorCode: "preparation_failed"}},
		{ID: "interrupted", OccurredAt: at.Add(2 * time.Second), Event: &events.DeployInterrupted{StackName: "app", Reason: "process_interrupted"}},
	} {
		require.NoError(t, subscriber.Handle(ctx, event))
	}
	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.EqualValues(t, 3, alerts[0].Occurrences)
	assert.Equal(t, domain.AlertStatusOpen, alerts[0].Status)
	assert.Equal(t, domain.AlertKindSyncFailed, alerts[0].Kind)
	assert.Equal(t, "sync_failed:stack:app", alerts[0].Fingerprint)
	assert.Equal(t, "Synchronization outcome unknown", alerts[0].Title)
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "success", OccurredAt: at.Add(3 * time.Second),
		Event: &events.DeploySuccess{DeployEvent: events.DeployEvent{StackName: "app"}},
	}))
	alerts, err = repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
}

func TestProcessInterruptionWaitsForOneRecoveryAttemptAndResolvesOnSuccess(t *testing.T) {
	ctx := t.Context()
	_, store := openAlertStore(t)
	subscriber := newTestTransactionalSubscriber(store)
	at := time.Now().UTC()
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "interrupted", OccurredAt: at,
		Event: &events.DeployInterrupted{
			StackName: "app", Reason: events.DeployInterruptReasonProcessInterrupted,
		},
	}))
	_, err := store.FindOpenByFingerprint(ctx, domain.SyncFailedFingerprint("app"))
	require.ErrorIs(t, err, domain.ErrAlertNotFound)

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "retry-interrupted", OccurredAt: at.Add(time.Second),
		Event: &events.DeployInterrupted{
			StackName: "app", Reason: events.DeployInterruptReasonProcessInterrupted,
		},
	}))
	opened, err := store.FindOpenByFingerprint(ctx, domain.SyncFailedFingerprint("app"))
	require.NoError(t, err)
	assert.EqualValues(t, 2, opened.Occurrences)
	assert.Equal(t, "Synchronization outcome unknown", opened.Title)
	assert.Equal(t, "Deployment outcome is unknown after interruption during an unknown stage. No detailed diagnostic was recorded.",
		opened.Message)

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "success", OccurredAt: at.Add(2 * time.Second),
		Event: &events.DeploySuccess{DeployEvent: events.DeployEvent{StackName: "app"}},
	}))
	resolved, err := store.Get(ctx, opened.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.AlertStatusResolved, resolved.Status)
}

func TestConfigurationChangedResolvesRemovedStackIdempotently(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte(`
stacks:
  - name: kept
    composeFile: kept.yaml
`), 0o600))
	cfg := &config.Config{Spec: config.Spec{GitOps: config.GitOpsSpec{Stacks: config.StacksSourceSpec{File: "stacks.yaml"}}}}
	_, err = cfg.Reload(dir)
	require.NoError(t, err)
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, &dispatcher.NopDispatcher{}, func(domain.AlertKind, string) []events.AlertRecipient { return nil }), cfg))
	at := time.Now().UTC()

	for index, stack := range []string{"removed", "kept"} {
		require.NoError(t, subscriber.Handle(ctx, events.Envelope{
			ID: stack, OccurredAt: at.Add(time.Duration(index) * time.Second),
			Event: &events.DeployFailed{DeployEvent: events.DeployEvent{StackName: stack}, Error: assert.AnError},
		}))
		require.NoError(t, subscriber.Handle(ctx, events.Envelope{
			ID: "service-" + stack, OccurredAt: at.Add(time.Duration(index) * time.Second),
			Event: &events.ServiceDrifted{
				StackName: stack, ServiceName: "api", Reason: "service is missing",
			},
		}))
	}
	configurationChanged := events.Envelope{
		ID: "configuration", OccurredAt: at.Add(2 * time.Second), Event: &events.ConfigurationChanged{},
	}
	for range 2 {
		require.NoError(t, subscriber.Handle(ctx, configurationChanged))
	}

	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 4)
	byResource := map[string]domain.Alert{}
	for _, alert := range alerts {
		byResource[alert.ResourceID] = alert
	}
	assert.Equal(t, domain.AlertStatusResolved, byResource["removed"].Status)
	require.NotNil(t, byResource["removed"].Resolution)
	assert.Equal(t, domain.ResolutionReasonResourceRemoved, byResource["removed"].Resolution.Reason)
	assert.Equal(t, "configuration", byResource["removed"].Resolution.EventID)
	assert.Equal(t, domain.AlertStatusOpen, byResource["kept"].Status)
	assert.Equal(t, domain.AlertStatusResolved, byResource["removed/api"].Status)
	require.NotNil(t, byResource["removed/api"].Resolution)
	assert.Equal(t, domain.ResolutionReasonResourceRemoved, byResource["removed/api"].Resolution.Reason)
	assert.Equal(t, domain.AlertStatusOpen, byResource["kept/api"].Status)
}

func TestServiceRemovedFromDesiredResolvesOnlyMatchingDriftAndOrdersDelayedEvents(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	repo := repository.NewSQLStore(db)
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, bus, noAlertRecipientsForResource), &config.Config{}))
	require.NoError(t, bus.Subscribe(events.TypeNameAlertResolved, "resolved-signal", subscriber))
	at := time.Now().UTC()

	for index, serviceName := range []string{"removed", "kept"} {
		require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{
			ID: "drift-" + serviceName, OccurredAt: at.Add(time.Duration(index) * time.Millisecond),
			Event: &events.ServiceDrifted{
				StackName: "app", ServiceName: serviceName, Commit: "old", Reason: "replicas differ",
			},
		}))
	}
	require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{
		ID: "sync-failed", OccurredAt: at,
		Event: &events.DeployFailed{DeployEvent: events.DeployEvent{StackName: "app"}, Error: assert.AnError},
	}))

	removed := events.Envelope{
		ID: "removed", OccurredAt: at.Add(2 * time.Second),
		Event: &events.ServiceRemovedFromDesired{StackName: "app", ServiceName: "removed", Commit: "new"},
	}
	require.NoError(t, subscriber.Handle(t.Context(), removed))
	require.NoError(t, subscriber.Handle(t.Context(), removed), "repeated delivery must be idempotent")
	require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{
		ID: "delayed-missed", OccurredAt: at.Add(time.Second),
		Event: &events.ServiceMissed{StackName: "app", ServiceName: "removed", Commit: "old"},
	}), "an older delayed event must be acknowledged without reopening the alert")
	require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{
		ID: "missing-alert", OccurredAt: at.Add(3 * time.Second),
		Event: &events.ServiceRemovedFromDesired{StackName: "app", ServiceName: "unknown", Commit: "new"},
	}))

	alerts, err := repo.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 3)
	byResource := make(map[string]domain.Alert, len(alerts))
	for _, alert := range alerts {
		byResource[alert.ResourceID] = alert
	}
	resolved := byResource["app/removed"]
	assert.Equal(t, domain.AlertStatusResolved, resolved.Status)
	require.NotNil(t, resolved.Resolution)
	assert.Equal(t, domain.ResolutionReasonResourceRemoved, resolved.Resolution.Reason)
	assert.Equal(t, "removed", resolved.Resolution.EventID)
	assert.Equal(t, domain.AlertStatusOpen, byResource["app/kept"].Status)
	assert.Equal(t, domain.AlertStatusOpen, byResource["app"].Status, "SyncFailed must remain unaffected")
	assert.Equal(t, 1, alertSignalCount(t, db, "AlertResolved"))
}

func TestTemporaryFailureCounterSurvivesRestartAndDuplicateDelivery(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	at := time.Now().UTC()
	eventsBeforeRestart := []events.Envelope{
		{ID: "temporary-1", OccurredAt: at, Event: &events.DeployFailed{
			DeployEvent: events.DeployEvent{StackName: "app"}, Error: temporaryError{message: "unavailable"},
		}},
		{ID: "temporary-2", OccurredAt: at.Add(time.Second), Event: &events.DeployFailed{
			DeployEvent: events.DeployEvent{StackName: "app"}, Error: temporaryError{message: "unavailable"},
		}},
	}

	db, err := storage.OpenSQLite(ctx, dir)
	require.NoError(t, err)
	subscriber := newTestTransactionalSubscriber(repository.NewSQLStore(db))
	for _, event := range eventsBeforeRestart {
		require.NoError(t, subscriber.Handle(ctx, event))
		require.NoError(t, subscriber.Handle(ctx, event), "duplicate delivery must not increment the counter")
	}
	require.NoError(t, db.Close())

	db, err = storage.OpenSQLite(ctx, dir)
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	subscriber = newTestTransactionalSubscriber(repo)
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "temporary-3", OccurredAt: at.Add(2 * time.Second), Event: &events.DeployFailed{
			DeployEvent: events.DeployEvent{StackName: "app"}, Error: temporaryError{message: "unavailable"},
		},
	}))

	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, uint64(3), alerts[0].Occurrences)
	assert.Equal(t, "temporary-3", alerts[0].OpenEventID)
}

func TestGitRepositoryAuthenticationFailureOpensAndRecoveryResolvesAlert(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	subscriber := newTestTransactionalSubscriber(repo)
	at := time.Now().UTC()

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "failed", OccurredAt: at, Event: &events.GitPullFailed{
			Repository: "git.example.com/team/app", Category: events.GitFailureAuthentication,
			Description: "Git repository authentication failed", TriggerReason: "manual",
		},
	}))
	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertKindGitRepositoryUnavailable, alerts[0].Kind)
	assert.Equal(t, domain.ResourceTypeRepository, alerts[0].ResourceType)
	assert.Equal(t, "git.example.com/team/app", alerts[0].ResourceID)
	assert.Equal(t, "authentication", alerts[0].ErrorCode)
	assert.EqualValues(t, 1, alerts[0].Occurrences)

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "recovered", OccurredAt: at.Add(time.Second), Event: &events.GitPullSucceeded{
			Repository: "git.example.com/team/app", TriggerReason: "startup",
		},
	}))
	alerts, err = repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
	assert.Equal(t, domain.ResolutionReasonRecovered, alerts[0].Resolution.Reason)
	assert.Equal(t, "recovered", alerts[0].Resolution.EventID)
}

func TestGitRepositoryChangeResolvesPreviousAsRemovedAndOrdersDelayedRecovery(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	subscriber := newTestTransactionalSubscriber(repo)
	at := time.Now().UTC()
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "old-failed", OccurredAt: at, Event: &events.GitPullFailed{
			Repository: "git.example.com/team/old", Category: events.GitFailureAuthentication,
			Description: "Git repository authentication failed",
		},
	}))
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "repository-changed", OccurredAt: at.Add(3 * time.Second), Event: &events.ConfigurationChanged{
			PreviousRepository: "git.example.com/team/old", Repository: "git.example.com/team/new",
		},
	}))
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "delayed-old-failure", OccurredAt: at.Add(time.Second), Event: &events.GitPullFailed{
			Repository: "git.example.com/team/old", Category: events.GitFailureAuthentication,
			Description: "Git repository authentication failed",
		},
	}))
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "delayed-old-success", OccurredAt: at.Add(2 * time.Second), Event: &events.GitPullSucceeded{
			Repository: "git.example.com/team/old",
		},
	}))
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "new-failed", OccurredAt: at.Add(4 * time.Second), Event: &events.GitPullFailed{
			Repository: "git.example.com/team/new", Category: events.GitFailureAuthentication,
			Description: "Git repository authentication failed",
		},
	}))

	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 2)
	byRepository := map[string]domain.Alert{}
	for _, alert := range alerts {
		byRepository[alert.ResourceID] = alert
	}
	old := byRepository["git.example.com/team/old"]
	assert.Equal(t, domain.AlertStatusResolved, old.Status)
	require.NotNil(t, old.Resolution)
	assert.Equal(t, domain.ResolutionReasonResourceRemoved, old.Resolution.Reason)
	assert.Equal(t, "repository-changed", old.Resolution.EventID)
	assert.Equal(t, domain.AlertStatusOpen, byRepository["git.example.com/team/new"].Status)

	var oldCounters int
	require.NoError(t, db.Get(ctx, &oldCounters,
		"SELECT count(*) FROM alert_failure_streaks WHERE fingerprint = ?",
		domain.GitRepositoryUnavailableFingerprint("git.example.com/team/old")))
	assert.Zero(t, oldCounters)
}

func TestGitRepositoryChangeBypassesUnreadyStackConfiguration(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	configStore := configstore.New(&config.Config{}, &dispatcher.NopDispatcher{})
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, &dispatcher.NopDispatcher{}, func(domain.AlertKind, string) []events.AlertRecipient { return nil }), configStore))
	at := time.Now().UTC()
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "old-failed", OccurredAt: at, Event: &events.GitPullFailed{
			Repository: "git.example.com/team/old", Category: events.GitFailureAuthentication,
			Description: "Git repository authentication failed",
		},
	}))
	require.NoError(t, repo.Create(ctx, domain.Alert{
		ID: "stack-alert", Fingerprint: domain.SyncFailedFingerprint("app"), Kind: domain.AlertKindSyncFailed,
		ResourceType: domain.ResourceTypeStack, ResourceID: "app", Status: domain.AlertStatusOpen,
		Title: "Synchronization failed", Occurrences: 1, OpenedAt: at, UpdatedAt: at,
		OpenEventID: "stack-failed", LatestEventID: "stack-failed",
	}))

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "repository-changed", OccurredAt: at.Add(time.Second), Event: &events.ConfigurationChanged{
			PreviousRepository: "git.example.com/team/old", Repository: "git.example.com/team/new",
		},
	}))

	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 2)
	for _, alert := range alerts {
		if alert.ResourceType == domain.ResourceTypeRepository {
			assert.Equal(t, domain.AlertStatusResolved, alert.Status)
			require.NotNil(t, alert.Resolution)
			assert.Equal(t, domain.ResolutionReasonResourceRemoved, alert.Resolution.Reason)
			continue
		}
		assert.Equal(t, domain.AlertStatusOpen, alert.Status, "repository-only event must not reconcile stacks")
	}
}

func TestGitRepositoryNetworkThresholdSurvivesRestartAndDeduplicatesDelivery(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	at := time.Now().UTC()
	newSubscriber := func(db storage.Database, repo *repository.SQLStore) *TransactionalSubscriber {
		bus := eventbus.NewOutboxDispatcher(outbox.New(db))
		alerts := lifecycle.NewLifecycle(repo, bus, func(domain.AlertKind, string) []events.AlertRecipient { return nil })
		subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo, alerts, &config.Config{}))
		require.NoError(t, bus.Subscribe(events.TypeNameAlertOpened, "test-open", subscriber))
		require.NoError(t, bus.Subscribe(events.TypeNameAlertResolved, "test-resolve", subscriber))
		return subscriber
	}
	db, err := storage.OpenSQLite(ctx, dir)
	require.NoError(t, err)
	subscriber := newSubscriber(db, repository.NewSQLStore(db))
	for index := range 2 {
		event := events.Envelope{
			ID: fmt.Sprintf("network-%d", index), OccurredAt: at.Add(time.Duration(index) * time.Second),
			Event: &events.GitPullFailed{
				Repository: "git.example.com/team/app", Category: events.GitFailureNetwork,
				Description: "Git repository is temporarily unreachable",
			},
		}
		require.NoError(t, subscriber.Handle(ctx, event))
		require.NoError(t, subscriber.Handle(ctx, event), "duplicate delivery must not increment the streak")
	}
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "configuration", OccurredAt: at.Add(1500 * time.Millisecond), Event: &events.ConfigurationChanged{},
	}), "configuration changes must not reset repository failure streaks")
	assert.Zero(t, alertSignalCount(t, db, events.TypeNameAlertOpened))
	require.NoError(t, db.Close())

	db, err = storage.OpenSQLite(ctx, dir)
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	subscriber = newSubscriber(db, repo)
	third := events.Envelope{
		ID: "network-2", OccurredAt: at.Add(2 * time.Second), Event: &events.GitPullFailed{
			Repository: "git.example.com/team/app", Category: events.GitFailureNetwork,
			Description: "Git repository is temporarily unreachable",
		},
	}
	require.NoError(t, subscriber.Handle(ctx, third))
	require.NoError(t, subscriber.Handle(ctx, third))
	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.EqualValues(t, 3, alerts[0].Occurrences)
	assert.Equal(t, 1, alertSignalCount(t, db, events.TypeNameAlertOpened))
	assert.EqualValues(t, 3, openedSnapshot(t, db).Occurrences)

	fourth := events.Envelope{
		ID: "network-3", OccurredAt: at.Add(3 * time.Second), Event: &events.GitPullFailed{
			Repository: "git.example.com/team/app", Category: events.GitFailureNetwork,
			Description: "Git repository is temporarily unreachable",
		},
	}
	require.NoError(t, subscriber.Handle(ctx, fourth))
	require.NoError(t, subscriber.Handle(ctx, fourth))
	alerts, err = repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1, "repeated failures must update one incident")
	assert.EqualValues(t, 4, alerts[0].Occurrences)
	var failures uint64
	require.NoError(t, db.Get(ctx, &failures,
		"SELECT failures FROM alert_failure_streaks WHERE fingerprint=?", alerts[0].Fingerprint))
	assert.EqualValues(t, 4, failures)
	assert.Equal(t, 1, alertSignalCount(t, db, events.TypeNameAlertOpened))
	assert.Zero(t, alertSignalCount(t, db, events.TypeNameAlertResolved))

	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "network-recovered", OccurredAt: at.Add(4 * time.Second), Event: &events.GitPullSucceeded{
			Repository: "git.example.com/team/app",
		},
	}))
	alerts, err = repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
	assert.Equal(t, 1, alertSignalCount(t, db, events.TypeNameAlertResolved))

	var counters int
	require.NoError(t, db.Get(ctx, &counters, "SELECT count(*) FROM alert_failure_streaks"))
	assert.Zero(t, counters, "recovery must reset the network failure counter")
	for index := range 2 {
		require.NoError(t, subscriber.Handle(ctx, events.Envelope{
			ID:         fmt.Sprintf("network-after-recovery-%d", index),
			OccurredAt: at.Add(time.Duration(5+index) * time.Second),
			Event: &events.GitPullFailed{
				Repository: "git.example.com/team/app", Category: events.GitFailureNetwork,
				Description: "Git repository is temporarily unreachable",
			},
		}))
	}
	alerts, err = repo.List(ctx, domain.ListFilter{Status: domain.AlertStatusOpen})
	require.NoError(t, err)
	assert.Empty(t, alerts, "a recovered network streak must start again below the threshold")
}

func TestGitRepositoryRecoveryIgnoresDelayedFailureAndResetsCounter(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewSQLStore(db)
	subscriber := newTestTransactionalSubscriber(repo)
	at := time.Now().UTC()
	failed := events.Envelope{ID: "001", OccurredAt: at, Event: &events.GitPullFailed{
		Repository: "git.example.com/team/app", Category: events.GitFailureAuthentication,
		Description: "Git repository authentication failed",
	}}
	recovered := events.Envelope{ID: "003", OccurredAt: at.Add(2 * time.Second), Event: &events.GitPullSucceeded{
		Repository: "git.example.com/team/app",
	}}
	delayed := events.Envelope{ID: "002", OccurredAt: at.Add(time.Second), Event: &events.GitPullFailed{
		Repository: "git.example.com/team/app", Category: events.GitFailureAuthentication,
		Description: "Git repository authentication failed",
	}}
	for _, event := range []events.Envelope{failed, recovered, delayed} {
		require.NoError(t, subscriber.Handle(ctx, event))
	}
	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
	assert.EqualValues(t, 1, alerts[0].Occurrences)

	var counters int
	require.NoError(t, db.Get(ctx, &counters, "SELECT count(*) FROM alert_failure_streaks"))
	assert.Zero(t, counters)
}

func TestGitNetworkDiagnosticReachesAlertAfterDurableCodec(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	store := repository.NewSQLStore(db)
	bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
	subscriber := NewTransactionalSubscriber(store, NewSubscriber(store,
		lifecycle.NewLifecycle(store, bus, noAlertRecipientsForResource), &config.Config{}))
	require.NoError(t, bus.Subscribe(events.TypeNameAlertOpened, "test-open", subscriber))
	const diagnostic = "Git repository connection refused"
	startedAt := time.Now().UTC()
	for i := range 3 {
		payload, encodeErr := codec.Encode(&events.GitPullFailed{
			Repository: "git.example.com/team/app", Category: events.GitFailureNetwork,
			Code: events.GitFailureCodeConnectionRefused, Description: diagnostic,
		})
		require.NoError(t, encodeErr)
		decoded, decodeErr := codec.Decode(events.TypeNameGitPullFailed, codec.Version, payload)
		require.NoError(t, decodeErr)
		require.NoError(t, subscriber.Handle(ctx, events.Envelope{
			ID:         fmt.Sprintf("git-failure-%d", i),
			OccurredAt: startedAt.Add(time.Duration(i) * time.Second), Event: decoded,
		}))
	}
	alerts, err := store.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, diagnostic, alerts[0].Message)
	assert.Equal(t, string(events.GitFailureCodeConnectionRefused), alerts[0].ErrorCode)
	assert.EqualValues(t, 3, alerts[0].Occurrences)
	assert.Equal(t, diagnostic, openedSnapshot(t, db).Message)
}

func TestGitLocalDiagnosticReachesAlertAfterDurableCodec(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	store := repository.NewSQLStore(db)
	subscriber := newTestTransactionalSubscriber(store)
	const diagnostic = "Local Git repository index could not be read"
	payload, err := codec.Encode(&events.GitPullFailed{
		Repository: "git.example.com/team/app", Category: events.GitFailureOther,
		Code: events.GitFailureCodeLocalIndexRead, Description: diagnostic,
	})
	require.NoError(t, err)
	decoded, err := codec.Decode(events.TypeNameGitPullFailed, codec.Version, payload)
	require.NoError(t, err)
	require.NoError(t, subscriber.Handle(ctx, events.Envelope{
		ID: "git-local-failure", OccurredAt: time.Now().UTC(), Event: decoded,
	}))
	alerts, err := store.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, diagnostic, alerts[0].Message)
	assert.Equal(t, string(events.GitFailureCodeLocalIndexRead), alerts[0].ErrorCode)
	assert.EqualValues(t, 1, alerts[0].Occurrences)
}

func TestDeploymentCompletionOutboxPreservesAlertThresholds(t *testing.T) {
	for _, phase := range []string{"apply", "verification", "cleanup"} {
		for _, temporary := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/temporary=%t", phase, temporary), func(t *testing.T) {
				ctx := context.Background()
				dir := t.TempDir()
				db, err := storage.OpenSQLite(ctx, dir)
				require.NoError(t, err)
				bus := eventbus.NewOutboxDispatcher(outbox.New(db))
				repo := repository.NewSQLStore(db)
				subscriber := newTestTransactionalSubscriber(repo)
				typ := events.TypeNameDeployFailed
				if phase == "verification" {
					typ = events.TypeNameDeployInterrupted
				}
				require.NoError(t, bus.Subscribe(typ, "alerts", subscriber))
				var deploymentID string
				for i := range 3 {
					service := deploymentcontroller.NewService(db, bus)
					attempt, startErr := service.StartIfChanged(ctx, "app", fmt.Sprint(i), compose.File{
						Compose: compose.Compose{Services: compose.Services{{Name: "api", Image: "api:1"}}},
					}, true, deploymentcontroller.StartOptions{ManualRetry: true, TargetServices: []string{"api"}})
					require.NoError(t, startErr)
					if i == 0 {
						deploymentID = attempt.DeploymentID
					} else {
						assert.Equal(t, deploymentID, attempt.DeploymentID,
							"failed retries must keep one alert-correlated deployment")
					}
					var cause error = errors.New("token=private-value")
					if temporary {
						cause = fmt.Errorf("wrapped: %w", temporaryError{message: "token=private-value"})
					}
					switch phase {
					case "apply":
						err = service.Complete(ctx, attempt.ID, deploymentcontroller.Completion{
							Outcome: deploymentcontroller.CompletionApplyFailed, Diagnostic: cause,
						})
					case "verification":
						err = service.Complete(ctx, attempt.ID, deploymentcontroller.Completion{
							Outcome: deploymentcontroller.CompletionVerificationInterrupted, Diagnostic: cause,
						})
					case "cleanup":
						observedAt := time.Now()
						err = service.Complete(ctx, attempt.ID, deploymentcontroller.Completion{
							Outcome: deploymentcontroller.CompletionCleanupFailed, Diagnostic: cause, ObservedAt: &observedAt,
						})
					}
					require.NoError(t, err)
					stored, readErr := deploymentstore.NewStore(db).Get(ctx, attempt.DeploymentID)
					require.NoError(t, readErr)
					assert.NotContains(t, stored.ErrorDiagnostic, "private-value")
					assert.Contains(t, stored.ErrorDiagnostic, "****")
					var payload string
					require.NoError(t, db.Get(ctx, &payload, "SELECT payload FROM outbox_events WHERE event_type=?", typ))
					assert.NotContains(t, payload, "private-value")
					assert.Contains(t, payload, fmt.Sprintf(`"temporary":%t`, temporary))
					// Reopen before delivery: the subscriber must consume the persisted classification.
					require.NoError(t, db.Close())
					db, err = storage.OpenSQLite(ctx, dir)
					require.NoError(t, err)
					bus = eventbus.NewOutboxDispatcher(outbox.New(db))
					repo = repository.NewSQLStore(db)
					subscriber = newTestTransactionalSubscriber(repo)
					require.NoError(t, bus.Subscribe(typ, "alerts", subscriber))
					processed, processErr := bus.ProcessNext(ctx)
					require.NoError(t, processErr)
					require.True(t, processed)
					alerts, listErr := repo.List(ctx, domain.ListFilter{})
					require.NoError(t, listErr)
					if temporary && i < 2 {
						assert.Empty(t, alerts)
					} else {
						require.Len(t, alerts, 1)
						assert.EqualValues(t, i+1, alerts[0].Occurrences)
						assert.NotContains(t, alerts[0].Message, "private-value")
					}
				}
				require.NoError(t, db.Close())
			})
		}
	}
}

func TestConvergenceFailureSkippedTicksDoNotIncreaseOccurrencesAndRecoveryResolves(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := storage.OpenSQLite(ctx, dir)
	require.NoError(t, err)
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	repo := repository.NewSQLStore(db)
	subscriber := newTestTransactionalSubscriber(repo)
	for _, typ := range []events.TypeName{events.TypeNameDeployFailed, events.TypeNameDeploySuccess} {
		require.NoError(t, bus.Subscribe(typ, "alerts", subscriber))
	}
	desired := compose.File{Compose: compose.Compose{Services: compose.Services{{Name: "api", Image: "api:1"}}}}
	lifecycle := deploymentcontroller.NewService(db, bus)
	attempt, err := lifecycle.StartIfChanged(ctx, "app", "first", desired, true, deploymentcontroller.StartOptions{TargetServices: desired.Compose.Services.Names()})
	require.NoError(t, err)
	for number := 1; number <= 2; number++ {
		require.NoError(t, lifecycle.Complete(ctx, attempt.ID, deploymentcontroller.Completion{Outcome: deploymentcontroller.CompletionConvergenceFailed, Diagnostic: errors.New("service api paused; task failed-task exit_code=1")}))
		processed, err := bus.ProcessNext(ctx)
		require.NoError(t, err)
		require.True(t, processed)
		for range 10 {
			skipped, err := lifecycle.StartIfChanged(ctx, "app", "tick", desired, true, deploymentcontroller.StartOptions{TargetServices: desired.Compose.Services.Names()})
			require.NoError(t, err)
			assert.Nil(t, skipped)
			processed, err := bus.ProcessNext(ctx)
			require.NoError(t, err)
			assert.False(t, processed)
		}
		alerts, err := repo.List(ctx, domain.ListFilter{})
		require.NoError(t, err)
		require.Len(t, alerts, 1)
		assert.EqualValues(t, number, alerts[0].Occurrences)
		assert.Equal(t, "Synchronization failed", alerts[0].Title)
		assert.Equal(t, "convergence_failed", alerts[0].ErrorCode)
		assert.Equal(t, "verification", alerts[0].FailureStage)
		// Reopen storage before the explicit retry. Neither suppression nor alert
		// correlation can depend on a process-local counter.
		require.NoError(t, db.Close())
		db, err = storage.OpenSQLite(ctx, dir)
		require.NoError(t, err)
		bus = eventbus.NewOutboxDispatcher(outbox.New(db))
		repo = repository.NewSQLStore(db)
		subscriber = newTestTransactionalSubscriber(repo)
		for _, typ := range []events.TypeName{events.TypeNameDeployFailed, events.TypeNameDeploySuccess} {
			require.NoError(t, bus.Subscribe(typ, "alerts", subscriber))
		}
		lifecycle = deploymentcontroller.NewService(db, bus)
		attempt, err = lifecycle.StartIfChanged(ctx, "app", "manual", desired, false, deploymentcontroller.StartOptions{ManualRetry: true, TargetServices: desired.Compose.Services.Names()})
		require.NoError(t, err)
		require.NotNil(t, attempt)
	}
	require.NoError(t, lifecycle.Complete(ctx, attempt.ID, deploymentcontroller.Completion{Outcome: deploymentcontroller.CompletionSucceeded}))
	processed, err := bus.ProcessNext(ctx)
	require.NoError(t, err)
	require.True(t, processed)
	alerts, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, domain.AlertStatusResolved, alerts[0].Status)
	assert.EqualValues(t, 2, alerts[0].Occurrences)
	require.NoError(t, db.Close())
}

func TestTransactionalSubscriberRollsBackAllConfigurationActionsOnPublicationFailure(t *testing.T) {
	ctx := t.Context()
	db, store := openAlertStore(t)
	cfg := &config.Config{}
	for _, stack := range []string{"first", "second"} {
		seedOpenStackAlert(t, store, cfg, stack)
	}
	partial := domain.SyncFailedFingerprint("partial")
	_, err := store.IncrementFailureStreak(ctx, partial)
	require.NoError(t, err)

	bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
	publisher := dispatcher.NewMockDispatcher(gomock.NewController(t))
	gomock.InOrder(
		publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(bus.Publish),
		publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(assert.AnError),
	)
	subscriber := NewTransactionalSubscriber(store, NewSubscriber(store,
		lifecycle.NewLifecycle(store, publisher, noAlertRecipientsForResource), cfg))
	require.NoError(t, bus.Subscribe(events.TypeNameAlertResolved, "test-alert-resolved", subscriber))
	event := events.Envelope{ID: "remove-stacks", OccurredAt: time.Now(), Event: &events.ConfigurationChanged{}}

	require.ErrorIs(t, subscriber.Handle(ctx, event), assert.AnError)
	assert.Equal(t, 0, alertSignalCount(t, db, "AlertResolved"))
	assertAlertStatus(t, store, "first", domain.AlertStatusOpen)
	assertAlertStatus(t, store, "second", domain.AlertStatusOpen)
	var streaks int
	require.NoError(t, db.Get(ctx, &streaks, "SELECT count(*) FROM alert_failure_streaks"))
	assert.Equal(t, 3, streaks)

	// The same envelope must still be eligible after the failed transaction.
	retry := NewTransactionalSubscriber(store, NewSubscriber(store,
		lifecycle.NewLifecycle(store, bus, noAlertRecipientsForResource), cfg))
	require.NoError(t, retry.Handle(ctx, event))
	require.NoError(t, retry.Handle(ctx, event))
	assert.Equal(t, 2, alertSignalCount(t, db, "AlertResolved"))
	assertAlertStatus(t, store, "first", domain.AlertStatusResolved)
	assertAlertStatus(t, store, "second", domain.AlertStatusResolved)
	require.NoError(t, db.Get(ctx, &streaks, "SELECT count(*) FROM alert_failure_streaks"))
	assert.Zero(t, streaks)
}

func TestDeletionIncidentSurvivesMissingStackUntilCompletion(t *testing.T) {
	for _, terminal := range []events.Type{events.TypeStackDeleted, events.TypeStackUnmanaged, events.TypeStackDeletionCancelled} {
		t.Run(terminal.String(), func(t *testing.T) {
			ctx := t.Context()
			db, err := storage.OpenSQLite(ctx, t.TempDir())
			require.NoError(t, err)
			defer db.Close()
			repo := repository.NewSQLStore(db)
			sub := newTestTransactionalSubscriber(repo)
			now := time.Now().UTC()
			for i, step := range []struct {
				event events.Event
				open  bool
			}{
				{&events.StackOrphaned{StackName: "gone", RequestID: "request"}, false},
				{&events.StackDeletion{Kind: events.TypeStackDeletionFailed, StackName: "gone", RequestID: "request"}, true},
				{&events.ConfigurationChanged{}, true},
				{&events.StackOrphaned{StackName: "gone", RequestID: "request"}, true},
				{&events.StackDeletion{Kind: terminal, StackName: "gone", RequestID: "request"}, false},
			} {
				env := events.Envelope{ID: fmt.Sprint(i), OccurredAt: now.Add(time.Duration(i) * time.Minute), Event: step.event}
				require.NoError(t, sub.Handle(ctx, env))
				alerts, err := repo.List(ctx, domain.ListFilter{Status: domain.AlertStatusOpen})
				require.NoError(t, err)
				if step.open {
					require.Len(t, alerts, 1)
					assert.Equal(t, domain.AlertKindStackDeletionFailed, alerts[0].Kind)
				} else {
					assert.Empty(t, alerts)
				}
			}
		})
	}
}
