package subscriber

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/configstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/application/lifecycle"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	eventbus "github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func TestStartupReloadResolvesOrphanedAlertWhenConfigurationIsUnchanged(t *testing.T) {
	dir := writeStackConfiguration(t, "kept")
	cfg := stackConfiguration()
	_, err := cfg.Reload(dir)
	require.NoError(t, err)
	db, repo := openAlertStore(t)
	seedOpenStackAlert(t, repo, cfg, "removed")
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	store := configstore.New(cfg, bus)
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, bus, noAlertRecipientsForResource), store))
	require.NoError(t, bus.Subscribe(events.TypeNameConfigurationChanged, "alert-management", subscriber))

	require.NoError(t, store.Reload(t.Context(), dir))
	require.NoError(t, store.Reload(t.Context(), dir))
	assertAlertStatus(t, repo, "removed", domain.AlertStatusOpen)

	handled, err := bus.ProcessNext(t.Context())
	require.NoError(t, err)
	require.True(t, handled)
	alert := assertAlertStatus(t, repo, "removed", domain.AlertStatusResolved)
	require.NotNil(t, alert.Resolution)
	assert.Equal(t, domain.ResolutionReasonResourceRemoved, alert.Resolution.Reason)
	handled, err = bus.ProcessNext(t.Context())
	require.NoError(t, err)
	assert.False(t, handled, "startup reconciliation must only be published once")
}

func TestPendingConfigurationEventWaitsForInitialGitReload(t *testing.T) {
	dir := writeStackConfiguration(t, "kept")
	cfg := stackConfiguration() // Startup has no Git checkout and no accepted stacks.
	db, repo := openAlertStore(t)
	seedOpenStackAlert(t, repo, cfg, "kept")
	seedOpenStackAlert(t, repo, cfg, "removed")
	seedOpenServiceDriftAlert(t, repo, cfg, "kept", "api")
	seedOpenServiceDriftAlert(t, repo, cfg, "removed", "api")
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	store := configstore.New(cfg, bus)
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, bus, noAlertRecipientsForResource), store))
	require.NoError(t, bus.Subscribe(events.TypeNameConfigurationChanged, "alert-management", subscriber))

	// Simulate an Outbox event persisted by the previous process.
	require.NoError(t, bus.Publish(t.Context(), &events.ConfigurationChanged{}))
	require.False(t, store.Ready())
	require.Error(t, store.Reload(t.Context(), t.TempDir()), "missing Git files must not mark the store ready")

	handled, err := bus.ProcessNext(t.Context())
	require.NoError(t, err)
	require.True(t, handled)
	assertAlertStatus(t, repo, "kept", domain.AlertStatusOpen)
	assertAlertStatus(t, repo, "removed", domain.AlertStatusOpen)
	assertAlertStatus(t, repo, "kept/api", domain.AlertStatusOpen)
	assertAlertStatus(t, repo, "removed/api", domain.AlertStatusOpen)

	var deliveryStatus string
	require.NoError(t, db.Get(t.Context(), &deliveryStatus,
		"SELECT status FROM outbox_deliveries WHERE subscription_id = ?", "alert-management"))
	assert.Equal(t, "pending", deliveryStatus, "early delivery must be retried rather than acknowledged")

	// Once the actual Git configuration loads, the old event can safely run.
	require.NoError(t, store.Reload(t.Context(), dir))
	require.True(t, store.Ready())
	_, err = db.Exec(t.Context(),
		"UPDATE outbox_deliveries SET available_at = ? WHERE status = 'pending'",
		time.Now().Add(-time.Minute).UTC())
	require.NoError(t, err)
	handled, err = bus.ProcessNext(t.Context())
	require.NoError(t, err)
	require.True(t, handled)
	assertAlertStatus(t, repo, "kept", domain.AlertStatusOpen)
	resolved := assertAlertStatus(t, repo, "removed", domain.AlertStatusResolved)
	require.NotNil(t, resolved.Resolution)
	assert.Equal(t, domain.ResolutionReasonResourceRemoved, resolved.Resolution.Reason)
	assertAlertStatus(t, repo, "kept/api", domain.AlertStatusOpen)
	removedService := assertAlertStatus(t, repo, "removed/api", domain.AlertStatusResolved)
	require.NotNil(t, removedService.Resolution)
	assert.Equal(t, domain.ResolutionReasonResourceRemoved, removedService.Resolution.Reason)
}

func TestEmptyStacksReloadPublishesAndResolvesAllStackAlerts(t *testing.T) {
	nonEmptyDir := writeStackConfiguration(t, "app")
	emptyDir := writeStackConfiguration(t)
	cfg := stackConfiguration()
	_, err := cfg.Reload(nonEmptyDir)
	require.NoError(t, err)
	db, repo := openAlertStore(t)
	seedOpenStackAlert(t, repo, cfg, "app")
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	store := configstore.New(cfg, bus)
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, bus, noAlertRecipientsForResource), store))
	require.NoError(t, bus.Subscribe(events.TypeNameConfigurationChanged, "alert-management", subscriber))

	require.NoError(t, store.Reload(t.Context(), nonEmptyDir))
	handled, err := bus.ProcessNext(t.Context())
	require.NoError(t, err)
	require.True(t, handled)
	assertAlertStatus(t, repo, "app", domain.AlertStatusOpen)

	require.NoError(t, store.Reload(t.Context(), emptyDir))
	handled, err = bus.ProcessNext(t.Context())
	require.NoError(t, err)
	require.True(t, handled, "transition to an empty stack list must publish ConfigurationChanged")
	alert := assertAlertStatus(t, repo, "app", domain.AlertStatusResolved)
	require.NotNil(t, alert.Resolution)
	assert.Equal(t, domain.ResolutionReasonResourceRemoved, alert.Resolution.Reason)
}

func TestRemovedStackResetsPartialFailureStreakAndIgnoresDelayedFailure(t *testing.T) {
	dir := writeStackConfiguration(t, "app")
	emptyDir := writeStackConfiguration(t)
	cfg := stackConfiguration()
	db, repo := openAlertStore(t)
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	store := configstore.New(cfg, bus)
	require.NoError(t, store.Reload(t.Context(), dir))
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, bus, noAlertRecipientsForResource), store))
	at := time.Now().UTC()

	for index := range 2 {
		require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{
			ID: fmt.Sprintf("temporary-%d", index), OccurredAt: at.Add(time.Duration(index) * time.Second),
			Event: &events.DeployFailed{
				DeployEvent: events.DeployEvent{StackName: "app"},
				Error:       temporaryError{message: "registry unavailable"},
			},
		}))
	}
	require.NoError(t, store.Reload(t.Context(), emptyDir))
	require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{
		ID: "configuration", OccurredAt: at.Add(3 * time.Second), Event: &events.ConfigurationChanged{},
	}))

	require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{
		ID: "delayed", OccurredAt: at.Add(2500 * time.Millisecond),
		Event: &events.DeployFailed{
			DeployEvent: events.DeployEvent{StackName: "app"}, Error: assert.AnError,
		},
	}))
	alerts, err := repo.List(t.Context(), domain.ListFilter{ResourceID: "app"})
	require.NoError(t, err)
	assert.Empty(t, alerts, "a delayed failure must not recreate state for a removed stack")

	require.NoError(t, store.Reload(t.Context(), dir))
	for index := range 2 {
		require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{
			ID: fmt.Sprintf("after-readd-%d", index), OccurredAt: at.Add(time.Duration(index+4) * time.Second),
			Event: &events.DeployFailed{
				DeployEvent: events.DeployEvent{StackName: "app"},
				Error:       temporaryError{message: "registry unavailable"},
			},
		}))
	}
	alerts, err = repo.List(t.Context(), domain.ListFilter{ResourceID: "app"})
	require.NoError(t, err)
	assert.Empty(t, alerts, "the removed stack must start a new failure streak when re-added")
}

func TestConcurrentReloadReadsAndOutboxConfigurationProcessing(t *testing.T) {
	nonEmptyDir := writeStackConfiguration(t, "app")
	emptyDir := writeStackConfiguration(t)
	cfg := stackConfiguration()
	_, err := cfg.Reload(nonEmptyDir)
	require.NoError(t, err)
	db, repo := openAlertStore(t)
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	store := configstore.New(cfg, bus)
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, bus, noAlertRecipientsForResource), store))
	require.NoError(t, bus.Subscribe(events.TypeNameConfigurationChanged, "alert-management", subscriber))

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	start := make(chan struct{})
	reloadsDone := make(chan struct{})
	errorsChannel := make(chan error, 3)
	var processed atomic.Int64
	var group sync.WaitGroup
	group.Go(func() {
		<-start
		defer close(reloadsDone)
		for i := range 5 {
			dir := emptyDir
			if i%2 == 1 {
				dir = nonEmptyDir
			}
			if reloadErr := store.Reload(ctx, dir); reloadErr != nil {
				errorsChannel <- fmt.Errorf("reload desired configuration: %w", reloadErr)
				return
			}
		}
	})
	group.Go(func() {
		<-start
		for {
			_ = store.Stacks()
			select {
			case <-reloadsDone:
				return
			default:
				runtime.Gosched()
			}
		}
	})
	group.Go(func() {
		<-start
		reloadsComplete := false
		for {
			handled, processErr := bus.ProcessNext(ctx)
			if processErr != nil {
				errorsChannel <- fmt.Errorf("process configuration event: %w", processErr)
				return
			}
			if handled {
				processed.Add(1)
				continue
			}
			if reloadsComplete {
				return
			}
			select {
			case <-reloadsDone:
				reloadsComplete = true
			default:
				runtime.Gosched()
			}
		}
	})
	close(start)
	done := make(chan struct{})
	go func() {
		group.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("concurrent configuration and outbox operations deadlocked")
	}
	close(errorsChannel)
	for operationErr := range errorsChannel {
		require.NoError(t, operationErr)
	}
	assert.Positive(t, processed.Load())
	assert.Empty(t, store.Stacks())
}

func stackConfiguration() *config.Config {
	return &config.Config{Spec: config.Spec{GitOps: config.GitOpsSpec{Stacks: config.StacksSourceSpec{File: "stacks.yaml"}}}}
}

func writeStackConfiguration(t *testing.T, stacks ...string) string {
	t.Helper()
	dir := t.TempDir()
	contents := "stacks: []\n"
	if len(stacks) > 0 {
		contents = "stacks:\n"
		for _, stack := range stacks {
			contents += "  - name: " + stack + "\n    composeFile: " + stack + ".yaml\n"
		}
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte(contents), 0o600))
	return dir
}

func openAlertStore(t *testing.T) (storage.Database, *repository.SQLStore) {
	t.Helper()
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db, repository.NewSQLStore(db)
}

func seedOpenStackAlert(t *testing.T, repo *repository.SQLStore, stacks config.StackProvider, stack string) {
	t.Helper()
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, &dispatcher.NopDispatcher{}, noAlertRecipientsForResource), stacks))
	require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{
		ID: "seed-" + stack, OccurredAt: time.Now().UTC(),
		Event: &events.DeployFailed{DeployEvent: events.DeployEvent{StackName: stack}, Error: assert.AnError},
	}))
}

func seedOpenServiceDriftAlert(
	t *testing.T, repo *repository.SQLStore, stacks config.StackProvider, stack, service string,
) {
	t.Helper()
	subscriber := NewTransactionalSubscriber(repo, NewSubscriber(repo,
		lifecycle.NewLifecycle(repo, &dispatcher.NopDispatcher{}, noAlertRecipientsForResource), stacks))
	require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{
		ID: "seed-" + stack + "-" + service, OccurredAt: time.Now().UTC(),
		Event: &events.ServiceDrifted{StackName: stack, ServiceName: service, Reason: "service is missing"},
	}))
}

func assertAlertStatus(
	t *testing.T, repo *repository.SQLStore, resource string, status domain.AlertStatus,
) domain.Alert {
	t.Helper()
	alerts, err := repo.List(t.Context(), domain.ListFilter{ResourceID: resource})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, status, alerts[0].Status)
	return alerts[0]
}
