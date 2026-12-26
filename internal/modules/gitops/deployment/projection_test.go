package deployment

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	gitopsmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func TestProjectionSubscriberIsIdempotentAndRejectsStaleAttempts(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	lifecycle := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})
	store := deploymentstore.NewStore(db)
	runtime := modelstore.NewSQLStore(db)
	subscriber := NewProjectionSubscriber(db, store, runtime)

	require.NoError(t, runtime.Update(t.Context(), func(rt *gitopsmodel.Runtime) { rt.Stacks["app"] = gitopsmodel.Stack{} }))
	first, err := lifecycle.StartIfChanged(t.Context(), "app", "first", projectionDesired("api:1"), true, deploymentcontroller.StartOptions{TargetServices: projectionDesired("api:1").Compose.Services.Names()})
	require.NoError(t, err)
	require.NoError(t, lifecycle.Complete(t.Context(), first.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionApplyFailed, Diagnostic: errors.New("apply failed"),
	}))
	retry, err := lifecycle.StartIfChanged(t.Context(), "app", "retry", projectionDesired("api:1"), true, deploymentcontroller.StartOptions{ManualRetry: true, TargetServices: projectionDesired("api:1").Compose.Services.Names()})
	require.NoError(t, err)
	require.NoError(t, lifecycle.Complete(t.Context(), retry.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionSucceeded,
	}))

	success := events.Envelope{ID: "success", Event: &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: retry.DeploymentID, AttemptID: retry.ID, StackName: "app", Commit: "retry",
	}}}
	require.NoError(t, subscriber.Handle(t.Context(), success))
	require.NoError(t, subscriber.Handle(t.Context(), success))
	stale := events.Envelope{ID: "stale", Event: &events.DeployFailed{DeployEvent: events.DeployEvent{
		DeploymentID: first.DeploymentID, AttemptID: first.ID, StackName: "app", Commit: "first",
	}, ErrorCode: "apply_failed"}}
	require.NoError(t, subscriber.Handle(t.Context(), stale))

	state, err := runtime.Read(t.Context())
	require.NoError(t, err)
	projected := state.Stacks["app"]
	assert.Equal(t, "first", projected.LastCommit)
	assert.Empty(t, projected.LastError)
	require.NoError(t, runtime.Update(t.Context(), func(rt *gitopsmodel.Runtime) { delete(rt.Stacks, "app") }))
	require.NoError(t, subscriber.Handle(t.Context(), success))
	removed, err := runtime.Read(t.Context())
	require.NoError(t, err)
	assert.NotContains(t, removed.Stacks, "app")
	assert.Equal(t, gitopsmodel.SyncStatus(gitopsmodel.SyncStatusSynced), projected.Services["api"].SyncStatus)
	assert.Equal(t, deploymentmodel.Succeeded, mustDeployment(t, store, retry.DeploymentID).Status)
}

func projectionDesired(image string) compose.File {
	return compose.File{Path: "app.yaml", Digest: image, Compose: compose.Compose{
		Services: compose.Services{{Name: "api", Image: image}},
	}}
}

func mustDeployment(t *testing.T, store *deploymentstore.Store, id string) deploymentmodel.Deployment {
	t.Helper()
	deployment, err := store.Get(t.Context(), id)
	require.NoError(t, err)
	return deployment
}

func TestProjectionIgnoresEventAfterNewerPreparationFailure(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	lifecycle := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})
	runtime := modelstore.NewSQLStore(db)
	subscriber := NewProjectionSubscriber(db, deploymentstore.NewStore(db), runtime)
	attempt, err := lifecycle.StartIfChanged(t.Context(), "app", "commit-a", projectionDesired("api:1"), true, deploymentcontroller.StartOptions{TargetServices: projectionDesired("api:1").Compose.Services.Names()})
	require.NoError(t, err)
	require.NoError(t, lifecycle.Complete(t.Context(), attempt.ID, deploymentcontroller.Completion{Outcome: deploymentcontroller.CompletionSucceeded}))
	require.NoError(t, runtime.Update(t.Context(), func(state *gitopsmodel.Runtime) {
		state.Stacks["app"] = gitopsmodel.Stack{
			LastCommit: "commit-b", LastError: "preparation_failed",
			StateUpdatedAt: time.Now().UTC().Add(time.Minute),
		}
	}))
	event := events.Envelope{ID: "late", Event: &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: attempt.DeploymentID, AttemptID: attempt.ID, StackName: "app", Commit: "commit-a",
	}}}
	require.NoError(t, subscriber.Handle(t.Context(), event))
	state, err := runtime.Read(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "commit-b", state.Stacks["app"].LastCommit)
	assert.Equal(t, "preparation_failed", state.Stacks["app"].LastError)
}

func TestProjectionSuccessRestoresServicesAndSourceDigest(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	lifecycle := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})
	runtime := modelstore.NewSQLStore(db)
	subscriber := NewProjectionSubscriber(db, deploymentstore.NewStore(db), runtime)
	desired := projectionDesired("api:1")
	desired.Digest = "source-compose-digest"
	attempt, err := lifecycle.StartIfChanged(t.Context(), "app", "commit", desired, true, deploymentcontroller.StartOptions{TargetServices: desired.Compose.Services.Names()})
	require.NoError(t, err)
	require.NoError(t, lifecycle.Complete(t.Context(), attempt.ID, deploymentcontroller.Completion{Outcome: deploymentcontroller.CompletionSucceeded}))
	require.NoError(t, runtime.Update(t.Context(), func(state *gitopsmodel.Runtime) {
		state.Stacks["app"] = gitopsmodel.Stack{
			LastError: "apply_failed",
			Services: map[string]gitopsmodel.Service{"api": {
				Image: "api:1", DesiredDigest: attempt.ServiceRevisions["api"].Digest, DesiredCommit: "desired-commit",
				SyncStatus: gitopsmodel.SyncStatusOutOfSync, SyncError: "apply_failed",
			}},
		}
	}))
	event := events.Envelope{ID: "success", Event: &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: attempt.DeploymentID, AttemptID: attempt.ID, StackName: "app", Commit: "commit",
	}}}
	require.NoError(t, subscriber.Handle(t.Context(), event))
	require.NoError(t, subscriber.Handle(t.Context(), event))
	state, err := runtime.Read(t.Context())
	require.NoError(t, err)
	stack := state.Stacks["app"]
	assert.Equal(t, "source-compose-digest", stack.SourceDigest)
	assert.Empty(t, stack.LastError)
	assert.Equal(t, gitopsmodel.SyncStatus(gitopsmodel.SyncStatusSynced), stack.Services["api"].SyncStatus)
	assert.Empty(t, stack.Services["api"].SyncError)
	assert.Equal(t, attempt.ServiceRevisions["api"].Digest, stack.Services["api"].DesiredDigest)
	assert.Equal(t, "desired-commit", stack.Services["api"].DesiredCommit)
}

func TestProjectRuntimePreservesDesiredRevisionForEveryOutcome(t *testing.T) {
	tests := []struct {
		name      string
		status    deploymentmodel.Status
		errorCode string
	}{
		{name: "succeeded", status: deploymentmodel.Succeeded},
		{name: "failed", status: deploymentmodel.Failed, errorCode: "apply_failed"},
		{name: "interrupted", status: deploymentmodel.Interrupted, errorCode: "interrupted"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runtime := &gitopsmodel.Runtime{Stacks: map[string]gitopsmodel.Stack{
				"app": {Services: map[string]gitopsmodel.Service{
					"api": {DesiredDigest: "desired-digest", DesiredCommit: "desired-commit"},
				}},
			}}
			attempt := deploymentmodel.Attempt{StartedAt: time.Now().UTC()}
			projectRuntime(runtime, deploymentmodel.Deployment{Stack: "app", Commit: "deployment-commit"},
				attempt, deploymentmodel.Prepared{Definition: projectionDesired("api:1")}, test.status, test.errorCode)

			service := runtime.Stacks["app"].Services["api"]
			assert.Equal(t, "desired-digest", service.DesiredDigest)
			assert.Equal(t, "desired-commit", service.DesiredCommit)
		})
	}
}

func TestProjectionUsesImmutableTargetRevision(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	lifecycle := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})
	runtime := modelstore.NewSQLStore(db)
	desired := projectionDesired("api:2")
	desired.Compose.Services = append(desired.Compose.Services, compose.Service{Name: "worker", Image: "worker:2"})
	attempt, err := lifecycle.StartIfChanged(t.Context(), "app", "stack-two", desired, true, deploymentcontroller.StartOptions{TargetServices: []string{"api"}, ServiceCommits: map[string]string{"api": "api-two"}})
	require.NoError(t, err)
	require.NoError(t, lifecycle.Complete(t.Context(), attempt.ID, deploymentcontroller.Completion{Outcome: deploymentcontroller.CompletionSucceeded}))
	worker := gitopsmodel.Service{Image: "worker:1", DesiredDigest: "worker-new", DesiredCommit: "worker-two", AppliedDigest: "worker-old", AppliedCommit: "worker-one", SyncStatus: gitopsmodel.SyncStatusOutOfSync, SyncAt: time.Now().UTC()}
	require.NoError(t, runtime.Update(t.Context(), func(state *gitopsmodel.Runtime) {
		state.Stacks["app"] = gitopsmodel.Stack{Services: map[string]gitopsmodel.Service{
			"api": {DesiredDigest: "newer-api-digest", DesiredCommit: "api-three"}, "worker": worker,
		}}
	}))
	subscriber := NewProjectionSubscriber(db, deploymentstore.NewStore(db), runtime)
	event := events.Envelope{ID: "completion", Event: &events.DeploySuccess{DeployEvent: events.DeployEvent{DeploymentID: attempt.DeploymentID, AttemptID: attempt.ID}}}
	for range 2 {
		require.NoError(t, subscriber.Handle(t.Context(), event))
	}
	state, err := runtime.Read(t.Context())
	require.NoError(t, err)
	assert.Equal(t, worker, state.Stacks["app"].Services["worker"])
	api := state.Stacks["app"].Services["api"]
	assert.Equal(t, "api-three", api.DesiredCommit)
	assert.Equal(t, "api-two", api.AppliedCommit)
	assert.Equal(t, attempt.ServiceRevisions["api"].Digest, api.AppliedDigest)
	assert.EqualValues(t, gitopsmodel.SyncStatusOutOfSync, api.SyncStatus)
}
