package syncrun

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/history"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/controller/stackloop"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"go.uber.org/mock/gomock"
)

func TestStackOrphanedOncePerAcceptedRemoval(t *testing.T) {
	ctx, ctrl, dir := t.Context(), gomock.NewController(t), t.TempDir()
	repo := gitx.NewMockRepository(ctrl)
	repo.EXPECT().WorkingDir().Return(dir).AnyTimes()
	reconciler := stackloop.NewMockStackReconciler(ctrl)
	reconciler.EXPECT().Reconcile(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	runner, store, queue := newTestRunner(t, repo, reconciler, 1)
	require.NoError(t, store.Update(ctx, func(rt *model.Runtime) {
		rt.Stacks["legacy"] = model.Stack{LastCommit: "old"}
	}))
	hist, err := history.NewSQLStore(runner.db, 10)
	require.NoError(t, err)
	bus := dispatcher.NewOutboxDispatcher(outbox.New(runner.db))
	require.NoError(t, bus.Subscribe(events.TypeNameStackOrphaned, "history", hist))
	runner.event = bus
	run := func(revision, content string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte(content), 0600))
		runner.run(ctx, Task{Reason: TriggerWebhook}, &gitx.PullResult{OldRevision: revision, NewRevision: revision})
		waitIdle(t, queue)
	}
	const app = "- {name: app, composeFile: app.yaml}"
	run("A", app)
	run("invalid", "[")
	require.Equal(t, "error", readSQLState(t, store).LastSyncResult)
	// A failed publication must leave the accepted list intact, even if a newer
	// revision restores app before the failed revision is retried.
	failing := dispatcher.NewMockDispatcher(ctrl)
	failing.EXPECT().Publish(gomock.Any(), &events.StackOrphaned{StackName: "app", Revision: "failed"}).
		Return(os.ErrPermission)
	runner.event = failing
	run("failed", "[]")
	require.Equal(t, "error", readSQLState(t, store).LastSyncResult)
	accepted := runner.configStore.Stacks()
	require.Len(t, accepted, 1)
	require.Equal(t, "app", accepted[0].Name)
	runner.event = bus
	run("restored", app)
	require.Equal(t, "restored", readSQLState(t, store).GitRevision)

	run("B", "[]")
	run("C", "[]")
	run("D", app)
	run("E", "- {name: renamed, composeFile: app.yaml}")
	runner.source = gitx.StackSourceID(config.GitOpsSpec{Git: config.GitSpec{Repository: "repo", Branch: "another"}})
	run("F", "[]")
	for {
		handled, err := bus.ProcessNext(ctx)
		require.NoError(t, err)
		if !handled {
			break
		}
	}
	entries, err := hist.Read(ctx)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	for i, revision := range []string{"B", "E"} {
		require.Equal(t, "app", entries[i].Details["stack_name"])
		require.Equal(t, revision, entries[i].Details["revision"])
	}
}

func TestStackOrphanedPublicationFailureRetriesAfterRestart(t *testing.T) {
	ctx, ctrl, dir := t.Context(), gomock.NewController(t), t.TempDir()
	repo := gitx.NewMockRepository(ctrl)
	repo.EXPECT().WorkingDir().Return(dir).AnyTimes()
	reconciler := stackloop.NewMockStackReconciler(ctrl)
	reconciler.EXPECT().Reconcile(gomock.Any(), gomock.Any()).Return(nil)
	runner, store, queue := newTestRunner(t, repo, reconciler, 1)
	path := filepath.Join(dir, "stacks.yaml")
	require.NoError(t, writeStacksFile(path, "app"))
	runner.run(ctx, Task{Reason: TriggerStartup}, &gitx.PullResult{NewRevision: "A"})
	waitIdle(t, queue)
	require.NoError(t, os.WriteFile(path, []byte("[]"), 0600))
	publisher := dispatcher.NewMockDispatcher(ctrl)
	publisher.EXPECT().Publish(gomock.Any(), &events.StackOrphaned{StackName: "app", Revision: "B"}).Return(os.ErrPermission)
	runner.event = publisher
	runner.run(ctx, Task{Reason: TriggerWebhook}, &gitx.PullResult{NewRevision: "B"})
	require.Equal(t, "error", readSQLState(t, store).LastSyncResult)
	restart := func() {
		next, _, _ := newTestRunner(t, repo, reconciler, 1)
		next.db, next.stateStore, next.event = runner.db, store, publisher
		next.run(ctx, Task{Reason: TriggerStartup}, &gitx.PullResult{NewRevision: "B"})
		require.Equal(t, "success", readSQLState(t, store).LastSyncResult)
	}
	publisher.EXPECT().Publish(gomock.Any(), &events.StackOrphaned{StackName: "app", Revision: "B"}).Return(nil)
	restart()
	restart()
}
