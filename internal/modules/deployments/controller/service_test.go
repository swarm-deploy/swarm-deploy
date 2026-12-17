package controller

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	eventbus "github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/history"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"go.uber.org/mock/gomock"
)

func TestAttemptStageTransitionsArePersistedWithTwoBoundaries(t *testing.T) {
	now := time.Date(2026, time.December, 17, 12, 0, 0, 0, time.UTC)
	db, service, _ := openService(t, WithClock(func() time.Time { return now }))
	attempt, err := service.StartIfChanged(
		t.Context(), "app", "commit", desiredServices("api"), true,
		StartOptions{TargetServices: []string{"api"}},
	)
	require.NoError(t, err)
	require.NotNil(t, attempt)

	now = now.Add(5 * time.Second)
	require.NoError(t, service.AdvanceStage(
		t.Context(), attempt.ID, deploymentmodel.PhaseVerification, deploymentmodel.StagePending,
	))
	now = now.Add(7 * time.Second)
	require.NoError(t, service.AdvanceStage(
		t.Context(), attempt.ID, deploymentmodel.PhaseCleanup, deploymentmodel.StageSkipped,
	))
	now = now.Add(3 * time.Second)
	require.NoError(t, service.Complete(t.Context(), attempt.ID, Completion{Outcome: CompletionSucceeded}))

	stored, err := deploymentstore.NewStore(db).Get(t.Context(), attempt.DeploymentID)
	require.NoError(t, err)
	require.Len(t, stored.Attempts, 1)
	stages := stored.Attempts[0].Stages
	require.Len(t, stages, 3)
	assert.Equal(t, []deploymentmodel.Phase{
		deploymentmodel.PhaseApply, deploymentmodel.PhaseVerification, deploymentmodel.PhaseCleanup,
	}, []deploymentmodel.Phase{stages[0].Phase, stages[1].Phase, stages[2].Phase})
	assert.Equal(t, []deploymentmodel.StageStatus{
		deploymentmodel.StageSucceeded, deploymentmodel.StageSkipped, deploymentmodel.StageSucceeded,
	}, []deploymentmodel.StageStatus{stages[0].Status, stages[1].Status, stages[2].Status})
	assert.Equal(t, attempt.StartedAt.Add(5*time.Second), *stages[0].FinishedAt)
	assert.Equal(t, attempt.StartedAt.Add(12*time.Second), *stages[1].FinishedAt)
	assert.Equal(t, attempt.StartedAt.Add(15*time.Second), *stages[2].FinishedAt)
}

func desiredServices(names ...string) compose.File {
	services := make(compose.Services, 0, len(names))
	for _, name := range names {
		services = append(services, compose.Service{Name: name, Image: "example/" + name + ":1"})
	}
	return compose.File{Path: "app.yaml", Digest: "source", Compose: compose.Compose{Services: services}}
}

func openService(t *testing.T, options ...ServiceOption) (storage.Database, *Service, *eventbus.OutboxDispatcher) {
	t.Helper()
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	return db, NewService(db, bus, options...), bus
}

func subscribe(t *testing.T, db storage.Database, bus *eventbus.OutboxDispatcher, types ...events.TypeName) {
	t.Helper()
	projection, err := history.NewSQLStore(db, 20)
	require.NoError(t, err)
	for _, eventType := range types {
		require.NoError(t, bus.Subscribe(eventType, "deployments-service-test", projection))
	}
}

func TestStartIfChangedCreatesNoopsAndRetries(t *testing.T) {
	db, service, _ := openService(t)
	store := deploymentstore.NewStore(db)

	for _, testCase := range []struct {
		name          string
		sourceChanged bool
		wantAttempt   bool
	}{
		{name: "initial targets despite unchanged source", wantAttempt: true, sourceChanged: false},
		{name: "initial changed source", sourceChanged: true, wantAttempt: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			attempt, err := service.StartIfChanged(
				t.Context(), testCase.name, "commit", desiredServices("api"), testCase.sourceChanged, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()},
			)
			require.NoError(t, err)
			assert.Equal(t, testCase.wantAttempt, attempt != nil)
		})
	}

	first, err := service.StartIfChanged(t.Context(), "retry", "first", desiredServices("api"), true, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()})
	require.NoError(t, err)
	require.NotNil(t, first)
	unchanged, err := service.StartIfChanged(t.Context(), "retry", "second", desiredServices("api"), true, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()})
	require.NoError(t, err)
	assert.Nil(t, unchanged)

	require.NoError(t, db.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return service.Complete(ctx, first.ID, Completion{Outcome: CompletionProcessInterrupted})
	}))
	retry, err := service.StartIfChanged(t.Context(), "retry", "third", desiredServices("api"), true, StartOptions{ManualRetry: true, TargetServices: desiredServices("api").Compose.Services.Names()})
	require.NoError(t, err)
	require.NotNil(t, retry)
	assert.Equal(t, first.DeploymentID, retry.DeploymentID)
	assert.Equal(t, 2, retry.Number)

	stored, err := store.Get(t.Context(), first.DeploymentID)
	require.NoError(t, err)
	assert.Equal(t, deploymentmodel.Running, stored.Status)
	assert.Equal(t, 2, stored.AttemptCount)
}

func TestStartIfChangedSkipsWriteTransactionForUnchangedSuccessfulDeployment(t *testing.T) {
	db, service, bus := openService(t)
	desired := desiredServices("api")
	first, err := service.StartIfChanged(
		t.Context(), "app", "first", desired, true,
		StartOptions{TargetServices: desired.Compose.Services.Names()},
	)
	require.NoError(t, err)
	require.NoError(t, service.Complete(t.Context(), first.ID, Completion{Outcome: CompletionSucceeded}))

	mocks := gomock.NewController(t)
	readDB := storage.NewMockDatabase(mocks)
	readDB.EXPECT().Dialect().Return(db.Dialect()).AnyTimes()
	readDB.EXPECT().Get(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(db.Get).AnyTimes()
	readDB.EXPECT().Select(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(db.Select).AnyTimes()
	service = NewService(readDB, bus)

	attempt, err := service.StartIfChanged(
		t.Context(), "app", "second", desired, false,
		StartOptions{TargetServices: desired.Compose.Services.Names()},
	)
	require.NoError(t, err)
	assert.Nil(t, attempt)
}

func TestReleaseBodyOnlyChangeDoesNotCreateDeployment(t *testing.T) {
	db, service, _ := openService(t)
	store := deploymentstore.NewStore(db)
	desired := desiredServices("api")
	desired.Releases = map[string]compose.ReleaseDescriptor{"api": {
		Source: "github", ExternalID: "org/api@1", Author: "alice", Body: "first",
	}}
	first, err := service.StartIfChanged(
		t.Context(), "app", "first", desired, true, StartOptions{TargetServices: []string{"api"}},
	)
	require.NoError(t, err)
	require.NotNil(t, first)
	require.NoError(t, service.Complete(t.Context(), first.ID, Completion{Outcome: CompletionSucceeded}))

	bodyChanged := desired
	bodyChanged.Digest = "changed-source"
	bodyChanged.Releases = map[string]compose.ReleaseDescriptor{"api": {
		Source: "github", ExternalID: "org/api@1", Author: "bob", Body: "second",
	}}
	next, err := service.StartIfChanged(
		t.Context(), "app", "second", bodyChanged, true, StartOptions{TargetServices: []string{"api"}},
	)
	require.NoError(t, err)
	assert.Nil(t, next)
	latest, snapshot, err := store.Latest(t.Context(), "app")
	require.NoError(t, err)
	assert.Equal(t, first.DeploymentID, latest.ID)
	assert.Equal(t, "first", snapshot.Definition.Releases["api"].Body,
		"metadata refreshes only on a later Deployment by MVP contract")

	imageChanged := bodyChanged
	imageChanged.Compose.Services = append(compose.Services(nil), bodyChanged.Compose.Services...)
	imageChanged.Compose.Services[0].Image = "example/api:2"
	changed, err := service.StartIfChanged(
		t.Context(), "app", "third", imageChanged, true, StartOptions{TargetServices: []string{"api"}},
	)
	require.NoError(t, err)
	require.NotNil(t, changed)
	assert.NotEqual(t, first.DeploymentID, changed.DeploymentID)
}

func TestStartIfChangedSupersedesAndPublishesAtomically(t *testing.T) {
	db, service, bus := openService(t)
	subscribe(t, db, bus, events.TypeNameDeployInterrupted, events.TypeNameServiceRemovedFromDesired)
	store := deploymentstore.NewStore(db)

	first, err := service.StartIfChanged(
		t.Context(), "app", "first", desiredServices("api", "worker"), true, StartOptions{TargetServices: desiredServices("api", "worker").Compose.Services.Names()},
	)
	require.NoError(t, err)
	second, err := service.StartIfChanged(
		t.Context(), "app", "second", desiredServices("api"), true, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()},
	)
	require.NoError(t, err)
	require.NotNil(t, second)

	previous, err := store.Get(t.Context(), first.DeploymentID)
	require.NoError(t, err)
	assert.Equal(t, deploymentmodel.Superseded, previous.Status)
	require.Len(t, previous.Attempts, 1)
	assert.Equal(t, deploymentmodel.Interrupted, previous.Attempts[0].Status)
	assert.Len(t, publications(t, db, events.TypeNameDeployInterrupted), 1)
	assert.Len(t, publications(t, db, events.TypeNameServiceRemovedFromDesired), 1)
}

func TestStartIfChangedCarriesUnresolvedServicesFromInterruptedRunningDeployment(t *testing.T) {
	for _, tc := range []struct {
		name           string
		removeWorker   bool
		wantUnresolved []string
	}{
		{name: "unchanged service retained", wantUnresolved: []string{"api", "worker"}},
		{name: "removed service excluded", removeWorker: true, wantUnresolved: []string{"api"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, service, _ := openService(t)
			store := deploymentstore.NewStore(db)

			first, err := service.StartIfChanged(t.Context(), "app", "first", desiredServices("api", "worker"), true, StartOptions{TargetServices: desiredServices("api", "worker").Compose.Services.Names()})
			require.NoError(t, err)
			require.NotNil(t, first)

			// A new digest supersedes the still-running attempt before it can verify its services.
			nextDesired := desiredServices("api", "worker")
			if tc.removeWorker {
				nextDesired = desiredServices("api")
			} else {
				nextDesired.Compose.Services[1].Image = "example/worker:2"
			}
			second, err := service.StartIfChanged(t.Context(), "app", "second", nextDesired, true, StartOptions{TargetServices: nextDesired.Compose.Services.Names()})
			require.NoError(t, err)
			require.NotNil(t, second)

			previous, err := store.Get(t.Context(), first.DeploymentID)
			require.NoError(t, err)
			assert.Equal(t, deploymentmodel.Superseded, previous.Status)
			assert.Equal(t, []string{"api", "worker"}, previous.Verification.UnresolvedServices)

			current, err := store.Get(t.Context(), second.DeploymentID)
			require.NoError(t, err)
			assert.Equal(t, tc.wantUnresolved, current.Verification.UnresolvedServices,
				"supersession must inherit interrupted verification obligations")
		})
	}
}

func TestStartIfChangedUsesSuccessfulBaselineForSemanticChanges(t *testing.T) {
	db, service, _ := openService(t)
	store := deploymentstore.NewStore(db)

	baselineAttempt, err := service.StartIfChanged(
		t.Context(), "app", "baseline", desiredServices("api"), true, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()},
	)
	require.NoError(t, err)
	require.NoError(t, service.Complete(t.Context(), baselineAttempt.ID, Completion{
		Outcome: CompletionSucceeded,
	}))

	target, err := service.StartIfChanged(
		t.Context(), "app", "target", desiredServices("api", "worker"), true, StartOptions{TargetServices: desiredServices("api", "worker").Compose.Services.Names()},
	)
	require.NoError(t, err)
	stored, err := store.Get(t.Context(), target.DeploymentID)
	require.NoError(t, err)
	assert.Equal(t, deploymentmodel.BasisSuccessfulBaseline, stored.ComparisonBasis)
	assert.Equal(t, baselineAttempt.DeploymentID, stored.BasisDeploymentID)
	assert.NotEmpty(t, stored.Changes)
	assert.NotZero(t, stored.Summary.Added)

	require.NoError(t, db.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return service.Complete(ctx, target.ID, Completion{Outcome: CompletionProcessInterrupted})
	}))
	retry, err := service.StartIfChanged(
		t.Context(), "app", "retry", desiredServices("api", "worker"), true, StartOptions{ManualRetry: true, TargetServices: desiredServices("api", "worker").Compose.Services.Names()},
	)
	require.NoError(t, err)
	assert.Equal(t, target.DeploymentID, retry.DeploymentID)
	retried, err := store.Get(t.Context(), target.DeploymentID)
	require.NoError(t, err)
	assert.Equal(t, baselineAttempt.DeploymentID, retried.BasisDeploymentID)
	assert.Equal(t, stored.Changes, retried.Changes)
}

func TestStartIfChangedRollsBackSupersessionWhenPublicationFails(t *testing.T) {
	db, service, bus := openService(t)
	subscribe(t, db, bus, events.TypeNameServiceRemovedFromDesired)
	store := deploymentstore.NewStore(db)

	first, err := service.StartIfChanged(
		t.Context(), "app", "first", desiredServices("api", "worker"), true, StartOptions{TargetServices: desiredServices("api", "worker").Compose.Services.Names()},
	)
	require.NoError(t, err)
	_, err = db.Exec(t.Context(), "CREATE TRIGGER reject_service_removal BEFORE INSERT ON outbox_events WHEN NEW.event_type='ServiceRemovedFromDesired' BEGIN SELECT RAISE(ABORT, 'outbox unavailable'); END")
	require.NoError(t, err)

	_, err = service.StartIfChanged(t.Context(), "app", "second", desiredServices("api"), true, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()})
	require.Error(t, err)
	latest, _, err := store.Latest(t.Context(), "app")
	require.NoError(t, err)
	assert.Equal(t, first.DeploymentID, latest.ID)
	assert.Equal(t, deploymentmodel.Running, latest.Status)
	assert.Empty(t, publications(t, db, events.TypeNameServiceRemovedFromDesired))
}

func TestStartIfChangedRollsBackInterruptionWhenDeploymentPersistenceFails(t *testing.T) {
	db, service, bus := openService(t)
	subscribe(t, db, bus, events.TypeNameDeployInterrupted)
	store := deploymentstore.NewStore(db)

	first, err := service.StartIfChanged(t.Context(), "app", "first", desiredServices("api"), true, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()})
	require.NoError(t, err)
	_, err = db.Exec(t.Context(), `CREATE TRIGGER reject_deployment BEFORE INSERT ON deployments
		WHEN NEW."commit"='second' BEGIN SELECT RAISE(ABORT, 'deployment unavailable'); END`)
	require.NoError(t, err)

	_, err = service.StartIfChanged(t.Context(), "app", "second", desiredServices("worker"), true, StartOptions{TargetServices: desiredServices("worker").Compose.Services.Names()})
	require.Error(t, err)
	latest, _, err := store.Latest(t.Context(), "app")
	require.NoError(t, err)
	assert.Equal(t, first.DeploymentID, latest.ID)
	assert.Equal(t, deploymentmodel.Running, latest.Status)
	assert.Empty(t, publications(t, db, events.TypeNameDeployInterrupted))
}

func publications(t *testing.T, db storage.Database, eventType events.TypeName) []outbox.Publication {
	t.Helper()
	result, err := outbox.New(db).ListPublications(t.Context(), outbox.ListFilter{EventType: eventType})
	require.NoError(t, err)
	return result
}
