package syncrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	dockernetwork "github.com/docker/docker/api/types/network"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/configstore"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/controller/gitpull"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/controller/networkloop"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/controller/stackloop"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/controller/stackqueue"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

const testWait = 5 * time.Second

func TestRunDispatchesStacksInPlanOrderAndContinuesAfterFailure(t *testing.T) {
	tests := []struct {
		name     string
		diff     []gitx.CommitFileDiff
		diffErr  error
		expected []string
	}{
		{name: "changed stacks first", diff: []gitx.CommitFileDiff{{NewPath: "stack-b.yaml"}}, expected: []string{"stack-b", "stack-a"}},
		{name: "diff failure keeps configured order", diffErr: errors.New("diff failed"), expected: []string{"stack-a", "stack-b"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repoDir := t.TempDir()
			require.NoError(t, writeStacks(filepath.Join(repoDir, "stacks.yaml"), []string{"stack-a", "stack-b"}))
			repository := gitx.NewMockRepository(ctrl)
			repository.EXPECT().WorkingDir().Return(repoDir).AnyTimes()
			repository.EXPECT().Diff(gomock.Any(), "old", "new").Return(tt.diff, tt.diffErr)
			reconciler := stackloop.NewMockStackReconciler(ctrl)
			calls := make([]any, 0, len(tt.expected))
			for index, name := range tt.expected {
				var reconcileErr error
				if index == 0 {
					reconcileErr = errors.New("deploy failed")
				}
				calls = append(calls, reconciler.EXPECT().Reconcile(gomock.Any(), stackloop.ReconciliationRequest{
					Stack: config.StackSpec{Name: name, ComposeFile: name + ".yaml"}, Commit: "new",
				}).Return(reconcileErr))
			}
			gomock.InOrder(calls...)
			runner, store, queue := newTestRunner(t, repository, reconciler, 1)

			runner.run(t.Context(), Task{Reason: TriggerPoll}, &gitx.PullResult{
				OldRevision: "old", NewRevision: "new", Updated: true,
			})

			waitIdle(t, queue)
			state := readSQLState(t, store)
			assert.Equal(t, syncRunResultSuccess, state.LastSyncResult, "stack failures are tracked per stack")
			assert.Empty(t, state.LastSyncError)
			assert.Equal(t, "new", state.GitRevision)
		})
	}
}

func TestRunDoesNotWaitForSlowStack(t *testing.T) {
	ctrl := gomock.NewController(t)
	repoDir := t.TempDir()
	require.NoError(t, writeStacks(filepath.Join(repoDir, "stacks.yaml"), []string{"slow", "fast"}))
	repository := gitx.NewMockRepository(ctrl)
	repository.EXPECT().WorkingDir().Return(repoDir).AnyTimes()
	reconciler := stackloop.NewMockStackReconciler(ctrl)

	slowStarted, releaseSlow := make(chan struct{}), make(chan struct{})
	fastCommits := make(chan string, 2)
	var slowCommits []string
	reconciler.EXPECT().Reconcile(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req stackloop.ReconciliationRequest) error {
			if req.Stack.Name == "fast" {
				fastCommits <- req.Commit
				return nil
			}
			slowCommits = append(slowCommits, req.Commit)
			if len(slowCommits) == 1 {
				close(slowStarted)
				<-releaseSlow
			}
			return nil
		}).Times(5)
	runner, store, queue := newTestRunner(t, repository, reconciler, 2)

	for _, revision := range []string{"r1", "r2", "r3"} {
		runner.run(t.Context(), Task{Reason: TriggerInterval}, &gitx.PullResult{OldRevision: revision, NewRevision: revision})
		if revision == "r1" {
			receive(t, slowStarted)
		}
		if revision != "r3" {
			assert.Equal(t, revision, receive(t, fastCommits), "the fast stack must not wait for the slow one")
		}
	}
	assert.Equal(t, "r3", readSQLState(t, store).GitRevision, "runs must complete while a stack is still deploying")

	close(releaseSlow)
	waitIdle(t, queue)
	assert.Equal(t, "r3", receive(t, fastCommits))
	assert.Equal(t, []string{"r1", "r3"}, slowCommits, "requests queued behind a busy stack are coalesced to the latest")
}

func TestRunDropsQueuedWorkOfStacksRemovedFromConfiguration(t *testing.T) {
	ctrl := gomock.NewController(t)
	repoDir := t.TempDir()
	stacksPath := filepath.Join(repoDir, "stacks.yaml")
	require.NoError(t, writeStacks(stacksPath, []string{"slow", "old"}))
	repository := gitx.NewMockRepository(ctrl)
	repository.EXPECT().WorkingDir().Return(repoDir).AnyTimes()
	reconciler := stackloop.NewMockStackReconciler(ctrl)
	slowStarted, releaseSlow := make(chan struct{}), make(chan struct{})
	var reconciled []string
	reconciler.EXPECT().Reconcile(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req stackloop.ReconciliationRequest) error {
			reconciled = append(reconciled, req.Stack.Name+"@"+req.Commit)
			if len(reconciled) == 1 {
				close(slowStarted)
				<-releaseSlow
			}
			return nil
		}).Times(2)
	runner, _, queue := newTestRunner(t, repository, reconciler, 1)

	// Revision A: the only worker is busy with slow, so old waits in the queue.
	runner.run(t.Context(), Task{Reason: TriggerInterval}, &gitx.PullResult{OldRevision: "A", NewRevision: "A"})
	receive(t, slowStarted)

	// Revision B removes old from the configuration.
	require.NoError(t, writeStacks(stacksPath, []string{"slow"}))
	runner.run(t.Context(), Task{Reason: TriggerInterval}, &gitx.PullResult{OldRevision: "B", NewRevision: "B"})

	close(releaseSlow)
	waitIdle(t, queue)
	assert.Equal(t, []string{"slow@A", "slow@B"}, reconciled, "old must never be deployed from revision A")
}

func TestRunFailureAfterConfigurationReloadDropsWaitingWork(t *testing.T) {
	ctrl := gomock.NewController(t)
	repoDir := t.TempDir()
	stacksPath, networksPath := filepath.Join(repoDir, "stacks.yaml"), filepath.Join(repoDir, "networks.yaml")
	require.NoError(t, writeStacks(stacksPath, []string{"slow", "waiting"}))
	require.NoError(t, os.WriteFile(networksPath, []byte("networks: []\n"), 0o600))
	repository := gitx.NewMockRepository(ctrl)
	repository.EXPECT().WorkingDir().Return(repoDir).AnyTimes()
	reconciler := stackloop.NewMockStackReconciler(ctrl)
	slowStarted, releaseSlow := make(chan struct{}), make(chan struct{})
	var reconciled []string
	reconciler.EXPECT().Reconcile(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req stackloop.ReconciliationRequest) error {
			reconciled = append(reconciled, req.Stack.Name+"@"+req.Commit)
			close(slowStarted)
			<-releaseSlow
			return nil
		})
	networkManager := swarm.NewMockNetworkManager(ctrl)
	networkManager.EXPECT().Get(gomock.Any(), "edge").Return(swarm.Network{}, errors.New("docker unavailable"))
	runner, store, queue, _ := newTestRunnerWithNetworks(t, repository, reconciler, 1, networkManager, "networks.yaml")

	// Revision A: the only worker is busy with slow, so waiting is queued.
	runner.run(t.Context(), Task{Reason: TriggerInterval}, &gitx.PullResult{OldRevision: "A", NewRevision: "A"})
	receive(t, slowStarted)

	// Revision B is accepted, but the run fails before stacks are dispatched.
	require.NoError(t, writeStacks(stacksPath, []string{"slow"}))
	require.NoError(t, os.WriteFile(networksPath, []byte("networks:\n  - name: edge\n    driver: overlay\n"), 0o600))
	runner.run(t.Context(), Task{Reason: TriggerInterval}, &gitx.PullResult{OldRevision: "B", NewRevision: "B"})
	state := readSQLState(t, store)
	assert.Equal(t, syncRunResultError, state.LastSyncResult)
	assert.Equal(t, "A", state.GitRevision, "revision B was never queued")

	close(releaseSlow)
	waitIdle(t, queue)
	assert.Equal(t, []string{"slow@A"}, reconciled)
}

func TestCleanupSkipsBusyStacks(t *testing.T) {
	ctrl := gomock.NewController(t)
	repoDir := t.TempDir()
	require.NoError(t, writeStacks(filepath.Join(repoDir, "stacks.yaml"), []string{"busy", "idle"}))
	repository := gitx.NewMockRepository(ctrl)
	repository.EXPECT().WorkingDir().Return(repoDir).AnyTimes()
	reconciler := stackloop.NewMockStackReconciler(ctrl)
	busyStarted, releaseBusy := make(chan struct{}), make(chan struct{})
	defer close(releaseBusy)
	reconciler.EXPECT().Reconcile(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req stackloop.ReconciliationRequest) error {
			if req.Stack.Name == "busy" {
				close(busyStarted)
				<-releaseBusy
			}
			return nil
		}).Times(2)
	runner, _, _ := newTestRunner(t, repository, reconciler, 2)
	runner.run(t.Context(), Task{Reason: TriggerInterval}, &gitx.PullResult{NewRevision: "revision"})
	receive(t, busyStarted)
	waitQueueState(t, runner, 0, 1)

	// Cleanup runs at the dispatched revision for the idle stack only.
	cleaned := make(chan struct{})
	reconciler.EXPECT().Cleanup(gomock.Any(), config.StackSpec{Name: "idle", ComposeFile: "idle.yaml"}, "revision").
		DoAndReturn(func(context.Context, config.StackSpec, string) error {
			close(cleaned)
			return nil
		})

	runner.Cleanup(t.Context())

	receive(t, cleaned)
}

func TestCleanupSkipsInvalidatedDispatchAfterFailedRun(t *testing.T) {
	ctrl := gomock.NewController(t)
	repoDir := t.TempDir()
	stacksPath, networksPath := filepath.Join(repoDir, "stacks.yaml"), filepath.Join(repoDir, "networks.yaml")
	require.NoError(t, writeStacks(stacksPath, []string{"app"}))
	require.NoError(t, os.WriteFile(networksPath, []byte("networks: []\n"), 0o600))
	repository := gitx.NewMockRepository(ctrl)
	repository.EXPECT().WorkingDir().Return(repoDir).AnyTimes()
	reconciler := stackloop.NewMockStackReconciler(ctrl)
	reconciler.EXPECT().Reconcile(gomock.Any(), gomock.Any()).Return(nil)
	networkManager := swarm.NewMockNetworkManager(ctrl)
	networkManager.EXPECT().Get(gomock.Any(), "edge").Return(swarm.Network{}, errors.New("docker unavailable"))
	runner, store, queue, _ := newTestRunnerWithNetworks(t, repository, reconciler, 1, networkManager, "networks.yaml")

	runner.run(t.Context(), Task{Reason: TriggerInterval}, &gitx.PullResult{OldRevision: "A", NewRevision: "A"})
	waitIdle(t, queue)
	// Revision B renames the stack and is accepted, but the run fails before stacks are dispatched.
	require.NoError(t, writeStacks(stacksPath, []string{"renamed"}))
	require.NoError(t, os.WriteFile(networksPath, []byte("networks:\n  - name: edge\n    driver: overlay\n"), 0o600))
	runner.run(t.Context(), Task{Reason: TriggerInterval}, &gitx.PullResult{OldRevision: "B", NewRevision: "B"})
	state := readSQLState(t, store)
	require.Equal(t, syncRunResultError, state.LastSyncResult)
	assert.Equal(t, "A", state.GitRevision, "revision B was never queued")

	// The accepted configuration invalidated A; cleanup must not recreate obsolete operations.
	runner.Cleanup(t.Context())
	waitIdle(t, queue)
}

func TestRunRejectedByStoppedQueue(t *testing.T) {
	ctrl := gomock.NewController(t)
	repoDir := t.TempDir()
	require.NoError(t, writeStacks(filepath.Join(repoDir, "stacks.yaml"), []string{"app"}))
	repository := gitx.NewMockRepository(ctrl)
	repository.EXPECT().WorkingDir().Return(repoDir).AnyTimes()
	// No Reconcile or Cleanup expectations: nothing may be queued after Stop.
	runner, store, queue := newTestRunner(t, repository, stackloop.NewMockStackReconciler(ctrl), 1)
	queue.Stop()

	runner.run(t.Context(), Task{Reason: TriggerInterval}, &gitx.PullResult{OldRevision: "A", NewRevision: "A"})

	state := readSQLState(t, store)
	assert.Equal(t, syncRunResultError, state.LastSyncResult, "a run whose stacks were not queued is not a success")
	assert.Equal(t, errQueueStopped.Error(), state.LastSyncError)
	assert.Empty(t, state.GitRevision, "nothing was queued")
	runner.Cleanup(t.Context())
}

func TestPollFailureUpdatesOnlyPollState(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := gitx.NewMockRepository(ctrl)
	repository.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{}, errors.New("git unavailable"))
	runner, store, _ := newTestRunner(t, repository, stackloop.NewMockStackReconciler(ctrl), 1)
	runner.Poll(t.Context())
	state := readSQLState(t, store)
	assert.Equal(t, syncRunResultError, state.LastPollResult)
	assert.Equal(t, "Git pull failed", state.LastPollError)
	assert.Empty(t, state.LastSyncResult)
}

func TestPollWithoutChangesDoesNotRunSynchronization(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := gitx.NewMockRepository(ctrl)
	repository.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{
		OldRevision: "same", NewRevision: "same",
	}, nil).Times(2)
	runner, store, _ := newTestRunner(t, repository, stackloop.NewMockStackReconciler(ctrl), 1)
	runner.Poll(t.Context())
	first := readSQLState(t, store)
	require.False(t, first.LastPollAt.IsZero())
	assert.Equal(t, "no_change", first.LastPollResult)
	assert.Empty(t, first.LastSyncResult)

	runner.Poll(t.Context())
	second := readSQLState(t, store)
	assert.True(t, second.LastPollAt.After(first.LastPollAt))
	first.LastPollAt = second.LastPollAt
	assert.Equal(t, first, second)
}

func TestPollRecoveryPublicationFailurePreservesRuntime(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, store := newSQLState(t)
	const remote = "https://git.example.com/team/app.git"
	identifier := gitx.RepositoryIdentifier(remote)
	require.NoError(t, store.Update(t.Context(), func(state *model.Runtime) {
		state.GitAccess = &model.GitAccess{Repository: identifier, Available: false}
		state.GitPullFailure = &model.GitPullFailure{Repository: identifier}
		state.LastPollAt, state.LastPollResult, state.LastPollError = time.Unix(1, 0), "error", "offline"
	}))
	before := readSQLState(t, store)

	repository := gitx.NewMockRepository(ctrl)
	repository.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{OldRevision: "same", NewRevision: "same"}, nil)
	publisher := dispatcher.NewMockDispatcher(ctrl)
	publisher.EXPECT().Publish(gomock.Any(), &events.GitPullSucceeded{Repository: identifier, TriggerReason: "poll"}).
		Return(errors.New("outbox unavailable"))
	metricGroup := metrics.NewGroup(metrics.CreateGroupParams{Namespace: "test_poll_recovery_rollback"})
	puller := gitpull.NewPuller(repository, gitpull.NewMonitor(db, store, publisher), metricGroup.Git,
		config.GitSpec{Repository: remote})
	runner := New(nil, repository, metricGroup, publisher, store, nil, puller, nil, db, config.GitOpsSpec{})

	runner.Poll(t.Context())

	assert.Equal(t, before, readSQLState(t, store))
}

func TestSyncTriggerRecordsGitPollWhenPulling(t *testing.T) {
	unchanged := gitx.PullResult{OldRevision: "old", NewRevision: "old"}
	updated := gitx.PullResult{OldRevision: "old", NewRevision: "new", Updated: true}
	for _, tc := range []struct {
		name   string
		reason TriggerReason
		result string
		pull   gitx.PullResult
	}{
		{name: "startup", reason: TriggerStartup, result: "updated", pull: updated},
		{name: "manual without changes", reason: TriggerManual, result: "no_change", pull: unchanged},
		{name: "manual with changes", reason: TriggerManual, result: "updated", pull: updated},
		{name: "webhook", reason: TriggerWebhook, result: "updated", pull: updated},
		{name: "poll", reason: TriggerPoll, result: "updated", pull: updated},
		{name: "interval", reason: TriggerInterval, pull: unchanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repoDir := t.TempDir()
			require.NoError(t, writeStacksFile(filepath.Join(repoDir, "stacks.yaml"), "app"))
			repository := gitx.NewMockRepository(ctrl)
			if tc.reason == TriggerInterval {
				repository.EXPECT().Head(gomock.Any()).Return(tc.pull.NewRevision, nil)
			} else {
				repository.EXPECT().Pull(gomock.Any()).Return(tc.pull, nil)
			}
			repository.EXPECT().WorkingDir().Return(repoDir)
			if tc.pull.Updated {
				repository.EXPECT().Diff(gomock.Any(), tc.pull.OldRevision, tc.pull.NewRevision).Return(nil, nil)
			}
			reconciler := stackloop.NewMockStackReconciler(ctrl)
			reconciler.EXPECT().Reconcile(gomock.Any(), stackloop.ReconciliationRequest{
				Stack:  config.StackSpec{Name: "app", ComposeFile: "app.yaml"},
				Commit: tc.pull.NewRevision, IsManual: tc.reason == TriggerManual,
			}).Return(nil)
			runner, store, queue := newTestRunner(t, repository, reconciler, 1)
			require.NoError(t, store.Update(t.Context(), func(state *model.Runtime) {
				state.LastPollAt, state.LastPollResult, state.LastPollError = time.Unix(1, 0), "error", "Git pull failed"
			}))
			before := readSQLState(t, store)

			if tc.reason == TriggerPoll {
				runner.Poll(t.Context())
			} else {
				runner.Run(t.Context(), Task{Reason: tc.reason})
			}

			waitIdle(t, queue)
			state := readSQLState(t, store)
			if tc.reason == TriggerInterval {
				assert.Equal(t, before.LastPollAt, state.LastPollAt)
				assert.Equal(t, before.LastPollResult, state.LastPollResult)
				assert.Equal(t, before.LastPollError, state.LastPollError)
			} else {
				assert.True(t, state.LastPollAt.After(before.LastPollAt))
				assert.Equal(t, tc.result, state.LastPollResult)
				assert.Empty(t, state.LastPollError)
			}
			assert.Equal(t, syncRunResultSuccess, state.LastSyncResult)
			assert.Equal(t, string(tc.reason), state.LastSyncReason)
			assert.Equal(t, tc.pull.NewRevision, state.GitRevision)
		})
	}
}

func TestRunPullFailureUpdatesPollAndSyncState(t *testing.T) {
	for _, reason := range []TriggerReason{TriggerStartup, TriggerWebhook, TriggerManual} {
		t.Run(string(reason), func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repository := gitx.NewMockRepository(ctrl)
			repository.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{}, errors.New("git unavailable"))
			runner, store, _ := newTestRunner(t, repository, stackloop.NewMockStackReconciler(ctrl), 1)

			runner.Run(t.Context(), Task{Reason: reason})

			state := readSQLState(t, store)
			assert.False(t, state.LastPollAt.IsZero())
			assert.Equal(t, syncRunResultError, state.LastPollResult)
			assert.Equal(t, "Git pull failed", state.LastPollError)
			assert.Equal(t, syncRunResultError, state.LastSyncResult)
			assert.Equal(t, string(reason), state.LastSyncReason)
			assert.Equal(t, "Git pull failed", state.LastSyncError)
		})
	}
}

func TestRunConfigurationReloadFailureKeepsDispatchedRevision(t *testing.T) {
	ctrl := gomock.NewController(t)
	repoDir := t.TempDir()
	stacksPath := filepath.Join(repoDir, "stacks.yaml")
	require.NoError(t, writeStacks(stacksPath, []string{"app"}))
	repository := gitx.NewMockRepository(ctrl)
	repository.EXPECT().WorkingDir().Return(repoDir).AnyTimes()
	reconciler := stackloop.NewMockStackReconciler(ctrl)
	reconciler.EXPECT().Reconcile(gomock.Any(), gomock.Any()).Return(nil)
	runner, store, queue := newTestRunner(t, repository, reconciler, 1)
	runner.run(t.Context(), Task{Reason: TriggerWebhook}, &gitx.PullResult{NewRevision: "dispatched"})
	waitIdle(t, queue)

	require.NoError(t, os.Remove(stacksPath))
	runner.run(t.Context(), Task{Reason: TriggerWebhook}, &gitx.PullResult{NewRevision: "failed"})

	state := readSQLState(t, store)
	assert.Equal(t, syncRunResultError, state.LastSyncResult)
	assert.NotEmpty(t, state.LastSyncError)
	assert.Equal(t, "dispatched", state.GitRevision, "a revision that was never queued must not be reported")
}

func newTestRunner(
	t *testing.T, repository gitx.Repository, reconciler stackloop.StackReconciler, parallelism int,
) (*Runner, *modelstore.SQLStore, *stackqueue.Queue) {
	t.Helper()
	runner, store, queue, _ := newTestRunnerWithNetworks(t, repository, reconciler, parallelism, nil, "")
	return runner, store, queue
}

func newTestRunnerWithNetworks(
	t *testing.T, repository gitx.Repository, reconciler stackloop.StackReconciler, parallelism int,
	networkManager swarm.NetworkManager, networksFile string,
) (*Runner, *modelstore.SQLStore, *stackqueue.Queue, storage.Database) {
	t.Helper()
	db, store := newSQLState(t)
	cfg := &config.Config{Spec: config.Spec{
		GitOps: config.GitOpsSpec{
			Git:      config.GitSpec{Repository: "repo"},
			Stacks:   config.StacksSourceSpec{File: "stacks.yaml"},
			Networks: config.NetworksSourceSpec{File: networksFile},
		},
	}}
	events := &dispatcher.NopDispatcher{}
	namespace := strings.NewReplacer("/", "_", " ", "_").Replace("test_" + t.Name())
	metricGroup := metrics.NewGroup(metrics.CreateGroupParams{Namespace: namespace})
	puller := gitpull.NewPuller(repository, gitpull.NewMonitor(db, store, events), metricGroup.Git, cfg.Spec.GitOps.Git)
	configuration := configstore.New(cfg, events)
	networkCoordinator := networkloop.NewCoordinator(db, configuration, store, networkloop.New(networkManager), events)
	queue := stackqueue.New(reconciler, metricGroup.Sync, parallelism)
	queue.Start(context.WithoutCancel(t.Context()))
	t.Cleanup(queue.Stop)
	return New(configuration, repository, metricGroup, events, store,
		networkCoordinator, puller, queue, db, cfg.Spec.GitOps), store, queue, db
}

func waitIdle(t *testing.T, queue *stackqueue.Queue) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testWait)
	defer cancel()
	require.NoError(t, queue.WaitIdle(ctx), "stack queue did not become idle")
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(testWait):
		require.FailNow(t, "timed out waiting for stack operation")
		var zero T
		return zero
	}
}

func TestRunBlocksObsoleteAdmissionDuringNetworkReconciliation(t *testing.T) {
	for _, outcome := range []string{"removed", "updated", "network failure", "canceled"} {
		t.Run(outcome, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repoDir := t.TempDir()
			stacksPath, networksPath := filepath.Join(repoDir, "stacks.yaml"), filepath.Join(repoDir, "networks.yaml")
			require.NoError(t, writeStacks(stacksPath, []string{"slow", "waiting"}))
			require.NoError(t, os.WriteFile(networksPath, []byte("networks: []\n"), 0o600))
			repository := gitx.NewMockRepository(ctrl)
			repository.EXPECT().WorkingDir().Return(repoDir).AnyTimes()
			reconciler := stackloop.NewMockStackReconciler(ctrl)
			slowStarted, releaseSlow, slowReturned := make(chan struct{}), make(chan struct{}), make(chan struct{})
			reconciler.EXPECT().Reconcile(gomock.Any(), stackloop.ReconciliationRequest{
				Stack: config.StackSpec{Name: "slow", ComposeFile: "slow.yaml"}, Commit: "A",
			}).DoAndReturn(func(context.Context, stackloop.ReconciliationRequest) error {
				close(slowStarted)
				<-releaseSlow
				close(slowReturned)
				return nil
			})
			networkManager := swarm.NewMockNetworkManager(ctrl)
			networkEntered, releaseNetwork := make(chan struct{}), make(chan struct{})
			networkManager.EXPECT().Get(gomock.Any(), "edge").DoAndReturn(func(ctx context.Context, _ string, _ ...dockernetwork.InspectOptions) (swarm.Network, error) {
				close(networkEntered)
				if outcome == "canceled" {
					<-ctx.Done()
					return swarm.Network{}, ctx.Err()
				}
				<-releaseNetwork
				if outcome == "network failure" {
					return swarm.Network{}, errors.New("network unavailable")
				}
				return swarm.Network{Name: "edge", Driver: "overlay", Labels: map[string]string{labelsdict.NetworkManagedKey: labelsdict.NetworkManagedValue}}, nil
			})
			runner, _, queue, _ := newTestRunnerWithNetworks(t, repository, reconciler, 1, networkManager, "networks.yaml")
			runner.run(t.Context(), Task{Reason: TriggerInterval}, &gitx.PullResult{NewRevision: "A"})
			receive(t, slowStarted)
			stacks := []string{"slow"}
			if outcome == "updated" {
				stacks = append(stacks, "waiting")
			}
			require.NoError(t, writeStacks(stacksPath, stacks))
			// Keep the existing driver so the successful Get result exactly matches the desired network.
			require.NoError(t, os.WriteFile(networksPath, []byte("networks:\n  - name: edge\n    driver: overlay\n"), 0o600))
			if outcome == "removed" || outcome == "updated" {
				for _, name := range stacks {
					reconciler.EXPECT().Reconcile(gomock.Any(), stackloop.ReconciliationRequest{
						Stack: config.StackSpec{Name: name, ComposeFile: name + ".yaml"}, Commit: "B",
					}).Return(nil)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			runDone := make(chan struct{})
			go func() {
				runner.run(ctx, Task{Reason: TriggerInterval}, &gitx.PullResult{OldRevision: "B", NewRevision: "B"})
				close(runDone)
			}()
			receive(t, networkEntered)
			close(releaseSlow)
			receive(t, slowReturned)
			waitQueueState(t, runner, 1, 0)
			// Cleanup must not recreate old A operations while B's networks are blocked.
			runner.Cleanup(t.Context())
			if outcome == "canceled" {
				cancel()
			} else {
				close(releaseNetwork)
			}
			receive(t, runDone)
			waitIdle(t, queue)
		})
	}
}

// waitQueueState confirms that queue.finish has released a worker while stage barriers remain closed.
func waitQueueState(t *testing.T, runner *Runner, pending, running int) {
	t.Helper()
	registry := prometheus.NewRegistry()
	registry.MustRegister(runner.metrics)
	require.Eventually(t, func() bool {
		families, err := registry.Gather()
		if err != nil {
			return false
		}
		observedPending, observedRunning := -1.0, -1.0
		for _, family := range families {
			switch {
			case strings.HasSuffix(family.GetName(), "_sync_stack_queue_pending"):
				observedPending = family.Metric[0].GetGauge().GetValue()
			case strings.HasSuffix(family.GetName(), "_sync_stack_queue_running"):
				observedRunning = family.Metric[0].GetGauge().GetValue()
			}
		}
		return observedPending == float64(pending) && observedRunning == float64(running)
	}, testWait, time.Millisecond, "queue did not release its worker while admission was closed")
}
