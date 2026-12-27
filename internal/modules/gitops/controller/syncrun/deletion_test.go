package syncrun

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/controller/stackloop"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/deletion"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestStackDeletionDispatch(t *testing.T) {
	for _, scenario := range []string{
		"confirmed interval", "failed poll", "local restoration", "in-flight pull", "network failure",
		"publication failure",
	} {
		t.Run(scenario, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ctx := t.Context()
			dir := t.TempDir()
			repo := gitx.NewMockRepository(ctrl)
			repo.EXPECT().WorkingDir().Return(dir).AnyTimes()
			reconciler := stackloop.NewMockStackReconciler(ctrl)
			var dispatched, reconciled []string
			reconciler.EXPECT().Reconcile(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, req stackloop.ReconciliationRequest) error {
					if req.DeletionID != "" {
						dispatched = append(dispatched, req.DeletionID)
					} else {
						reconciled = append(reconciled, req.Stack.Name+"@"+req.Commit)
					}
					return nil
				}).AnyTimes()
			networks := swarm.NewMockNetworkManager(ctrl)
			runner, store, queue, db := newTestRunnerWithNetworks(t, repo, reconciler, 1, networks, "networks.yaml")
			services := swarm.NewMockServiceManager(ctrl)
			configs := swarm.NewMockConfigManager(ctrl)
			secrets := swarm.NewMockSecretManager(ctrl)
			services.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
			configs.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
			secrets.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
			networks.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
			var bus dispatcher.Dispatcher = &dispatcher.NopDispatcher{}
			if scenario == "publication failure" {
				publisher := dispatcher.NewMockDispatcher(ctrl)
				orphaned := gomock.AssignableToTypeOf(&events.StackOrphaned{})
				publisher.EXPECT().Publish(gomock.Any(), orphaned).Return(assert.AnError)
				publisher.EXPECT().Publish(gomock.Any(), orphaned).Return(nil)
				bus = publisher
			}
			cfg := &config.Config{Spec: config.Spec{GitOps: config.GitOpsSpec{
				Git: config.GitSpec{Repository: "repo"}, Stacks: config.StacksSourceSpec{File: "stacks.yaml"},
			}}}
			d := deletion.New(cfg, db, runner.configStore, store, deploymentstore.NewStore(db),
				syncpause.NewService(db, store, runner.configStore, bus), bus,
				&swarm.Swarm{Services: services, Configs: configs, Secrets: secrets, Networks: networks}, repo)
			d.BindQueue(queue.Busy)
			runner.Deletions = d

			const app = "- {name: app, composeFile: app.yaml}"
			run := func(reason TriggerReason) {
				runner.Run(ctx, Task{Reason: reason})
				waitIdle(t, queue)
			}
			sync := func(reason TriggerReason, revision, stacks, shared string) {
				t.Helper()
				repo.EXPECT().Pull(gomock.Any()).DoAndReturn(func(context.Context) (gitx.PullResult, error) {
					require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte(stacks), 0o600))
					require.NoError(t, os.WriteFile(filepath.Join(dir, "networks.yaml"), []byte(shared), 0o600))
					return gitx.PullResult{OldRevision: revision, NewRevision: revision}, nil
				})
				run(reason)
			}
			sync(TriggerStartup, "A", app, "[]")
			interval := func(revision string) {
				repo.EXPECT().Head(gomock.Any()).Return(revision, nil)
				run(TriggerInterval)
			}
			if scenario == "publication failure" {
				sync(TriggerWebhook, "B", "[]", "[]")
				require.Equal(t, "error", readSQLState(t, store).LastSyncResult)
				accepted := runner.configStore.Stacks()
				require.Len(t, accepted, 1)
				require.Equal(t, "app", accepted[0].Name)
				rows, err := d.List(ctx)
				require.NoError(t, err)
				require.Empty(t, rows)

				sync(TriggerWebhook, "C", app, "[]")
				sync(TriggerWebhook, "D", "[]", "[]")
				rows, err = d.List(ctx)
				require.NoError(t, err)
				require.Len(t, rows, 1)
				require.Equal(t, "D", rows[0].Revision)
				require.Empty(t, dispatched)
				return
			}
			stacks := "[]"
			if scenario == "failed poll" {
				stacks = "- {name: other, composeFile: other.yaml}"
			}
			sync(TriggerWebhook, "B", stacks, "[]")
			if scenario == "confirmed interval" {
				interval("B")
				require.Empty(t, dispatched)
			}
			rows, err := d.List(ctx)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			p, err := d.Review(ctx, "app", rows[0].ID)
			require.NoError(t, err)
			confirm := func() {
				_, err := d.Decide(ctx, "app", p.ID, "confirm", p.Fingerprint, "alice")
				require.NoError(t, err)
			}
			if scenario == "in-flight pull" {
				repo.EXPECT().Pull(gomock.Any()).DoAndReturn(func(context.Context) (gitx.PullResult, error) {
					confirm()
					return gitx.PullResult{OldRevision: "B", NewRevision: "B"}, nil
				})
				run(TriggerWebhook)
				require.Equal(t, []string{p.ID}, dispatched)
				return
			}
			confirm()
			switch scenario {
			case "confirmed interval":
				interval("B")
				require.Equal(t, []string{p.ID}, dispatched)
			case "failed poll":
				repo.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{}, assert.AnError)
				runner.Poll(ctx)
				interval("C")
				require.Equal(t, []string{p.ID}, dispatched)
				require.Equal(t, []string{"app@A", "other@B", "other@C"}, reconciled)
			case "local restoration":
				require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte(app), 0o600))
				interval("C")
				rows, err = d.List(ctx)
				require.NoError(t, err)
				require.Empty(t, rows)
				require.Empty(t, dispatched)
			case "network failure":
				networks.EXPECT().Get(gomock.Any(), "edge").Return(swarm.Network{}, assert.AnError)
				sync(TriggerWebhook, "C", app, "- {name: edge, driver: overlay}")
				require.Equal(t, "error", readSQLState(t, store).LastSyncResult)
				rows, err = d.List(ctx)
				require.NoError(t, err)
				require.Empty(t, rows)
				networks.EXPECT().Get(gomock.Any(), "edge").Return(swarm.Network{}, assert.AnError)
				sync(TriggerWebhook, "D", "[]", "- {name: edge, driver: overlay}")
				rows, err = d.List(ctx)
				require.NoError(t, err)
				require.Len(t, rows, 1)
				request := rows[0]
				require.Equal(t, "D", request.Revision)
				_, err = d.Review(ctx, "app", request.ID)
				require.ErrorIs(t, err, deletion.ErrConflict)
				sync(TriggerWebhook, "E", "[]", "[]")
				rows, err = d.List(ctx)
				require.NoError(t, err)
				require.Len(t, rows, 1)
				require.Equal(t, request.ID, rows[0].ID)
				require.NotEqual(t, p.ID, rows[0].ID)
				require.Equal(t, "pending", rows[0].Status)
				require.Empty(t, dispatched)
			}
		})
	}
}
