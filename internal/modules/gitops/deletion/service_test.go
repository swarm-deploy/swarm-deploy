package deletion_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/history"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/deletion"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

const initial = "stacks:\n  - name: app\n    composeFile: app.yaml\n"

type fixture struct {
	cfg      *config.Config
	dir      string
	db       storage.Database
	rt       *modelstore.SQLStore
	bus      *dispatcher.OutboxDispatcher
	sw       *swarm.Swarm
	services *swarm.MockServiceManager
	live     []swarm.StackService
	networks []swarm.Network
	flow     *deletion.Service
	git      *git.MockRepository
}

func setup(t *testing.T) *fixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	db := testutil.OpenSQLite(t)
	dir := t.TempDir()
	services := swarm.NewMockServiceManager(ctrl)
	secrets := swarm.NewMockSecretManager(ctrl)
	configs := swarm.NewMockConfigManager(ctrl)
	networks := swarm.NewMockNetworkManager(ctrl)
	f := &fixture{
		dir: dir,
		db:  db,
		rt:  modelstore.NewSQLStore(db),
		bus: dispatcher.NewOutboxDispatcher(outbox.New(db)),
		cfg: &config.Config{
			Spec: config.Spec{
				DataDir: t.TempDir(),
				GitOps: config.GitOpsSpec{
					Stacks: config.StacksSourceSpec{File: "stacks.yaml"},
					Git:    config.GitSpec{Branch: "master", Repository: dir},
				},
			},
		},
		services: services,
		git:      git.NewMockRepository(ctrl),
		sw:       &swarm.Swarm{Services: services, Configs: configs, Secrets: secrets, Networks: networks},
	}
	services.EXPECT().
		ListServices(gomock.Any(), swarm.ListServicesFilter{}).
		DoAndReturn(func(context.Context, swarm.ListServicesFilter) ([]swarm.StackService, error) { return f.live, nil }).
		AnyTimes()
	services.EXPECT().Inspect(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, id string) (dockerswarm.Service, error) {
			for _, live := range f.live {
				if live.ID == id {
					return dockerswarm.Service{ID: id, Spec: dockerswarm.ServiceSpec{
						Annotations: dockerswarm.Annotations{Name: live.FullName, Labels: live.Labels},
					}}, nil
				}
			}
			return dockerswarm.Service{}, swarm.ErrServiceNotFound
		}).AnyTimes()
	secrets.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	networks.EXPECT().List(gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, swarm.ListNetworksFilter) ([]swarm.Network, error) { return f.networks, nil }).AnyTimes()
	configs.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	f.live = []swarm.StackService{
		{
			ID:       "one",
			FullName: "app_api",
			Labels: map[string]string{
				labelsdict.StackNamespace:         "app",
				labelsdict.ServiceManagedLabelKey: "true",
			},
		},
	}
	hist, err := history.NewSQLStore(db, 100)
	require.NoError(t, err)
	require.NoError(t, f.bus.Subscribe(events.TypeNameStackOrphaned, "history", hist))
	f.restart()
	return f
}

func (f *fixture) restart() {
	f.flow = deletion.New(
		f.cfg,
		f.db,
		f.cfg,
		f.rt,
		deploymentstore.NewStore(f.db),
		syncpause.NewService(f.db, f.rt, f.cfg, f.bus),
		f.bus,
		f.sw, f.git,
	)
	f.flow.BindQueue(func(string) bool { return false })
}

func (f *fixture) sync(t *testing.T, content string) []deletion.Plan {
	t.Helper()
	return f.syncRevision(t, "revision", content)
}

func (f *fixture) syncRevision(t *testing.T, revision, content string) []deletion.Plan {
	t.Helper()
	f.flow.BeginReload()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "stacks.yaml"), []byte(content), 0600))
	var work []deletion.Plan
	_, err := f.cfg.ReloadWithStackCommit(func(stacks []config.StackSpec) error {
		var commitErr error
		work, commitErr = f.flow.CommitStacks(t.Context(), stacks, revision)
		return commitErr
	}, f.dir)
	require.NoError(t, err)
	f.flow.Activate(revision)
	return work
}

func (f *fixture) pending(t *testing.T) deletion.Plan {
	f.sync(t, initial)
	f.sync(t, "stacks: []")
	rows, err := f.flow.List(t.Context())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	p, err := f.flow.Review(t.Context(), "app", rows[0].ID)
	require.NoError(t, err)
	return p
}

func TestOrphanedAndUnmanagedAreSeparateTransitions(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	hist, err := history.NewSQLStore(f.db, 10)
	require.NoError(t, err)
	require.NoError(t, f.bus.Subscribe(events.TypeNameStackUnmanaged, "history", hist))
	p := f.pending(t)
	f.restart()
	f.syncRevision(t, "another", "[]")
	read := func() []history.Entry {
		t.Helper()
		for {
			handled, err := f.bus.ProcessNext(ctx)
			require.NoError(t, err)
			if !handled {
				break
			}
		}
		entries, err := hist.Read(ctx)
		require.NoError(t, err)
		return entries
	}
	entries := read()
	require.Len(t, entries, 1)
	require.Equal(t, events.TypeStackOrphaned, entries[0].Type)
	require.Equal(t, p.ID, entries[0].Details["request_id"])
	require.Equal(t, "revision", entries[0].Details["revision"])
	review, err := f.flow.Review(ctx, "app", p.ID)
	require.NoError(t, err)
	_, err = f.flow.Decide(ctx, "app", p.ID, "orphan", review.Fingerprint, "alice")
	require.NoError(t, err)
	entries = read()
	require.Len(t, entries, 2)
	require.Equal(t, events.TypeStackUnmanaged, entries[1].Type)
	require.Equal(t, p.ID, entries[1].Details["request_id"])
	assert.Equal(t, "alice", entries[1].Details["username"])
	assert.NotContains(t, entries[1].Details, "actor")
}

func TestConfirmOnceAndResumeAfterRestart(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	require.NoError(t, f.rt.Update(ctx, func(rt *model.Runtime) { rt.Stacks["stale"] = model.Stack{} }))
	p := f.pending(t)
	require.Len(t, p.Resources, 1)
	require.True(t, p.Resources[0].Remove)
	f.restart()
	require.Empty(t, f.sync(t, "[]"))
	publications, err := outbox.New(f.db).ListPublications(ctx, outbox.ListFilter{})
	require.NoError(t, err)
	require.Len(t, publications, 1)
	f.live[0].ID = "replacement"
	_, err = f.flow.Decide(ctx, "app", p.ID, "confirm", p.Fingerprint, "alice")
	require.ErrorIs(t, err, deletion.ErrConflict)
	p, err = f.flow.Review(ctx, "app", p.ID)
	require.NoError(t, err)
	result := make(chan error, 2)
	for _, actor := range []string{"alice", "bob"} {
		go func() { _, err := f.flow.Decide(ctx, "app", p.ID, "confirm", p.Fingerprint, actor); result <- err }()
	}
	errs := []error{<-result, <-result}
	require.ElementsMatch(t, []error{nil, deletion.ErrConflict}, errs)
	f.restart()
	require.NoError(t, f.flow.Execute(ctx, "app", p.ID))
	require.Len(t, f.sync(t, "[]"), 1)
	f.services.EXPECT().
		Remove(gomock.Any(), "replacement").
		DoAndReturn(func(context.Context, string) error { f.live = nil; return nil })
	require.NoError(t, f.flow.Execute(ctx, "app", p.ID))
	rt, err := f.rt.Read(ctx)
	require.NoError(t, err)
	assert.NotContains(t, rt.Stacks, "app")
	assert.Contains(t, rt.Stacks, "stale")
	f.sync(t, "[]")
	rows, err := f.flow.List(ctx)
	require.NoError(t, err)
	assert.Empty(t, rows)
}

func TestRestoreBeforeExecutionAndOrphan(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	p := f.pending(t)
	rt, err := f.rt.Read(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, rt.Stacks["app"].ID)
	_, err = f.flow.Decide(ctx, "app", p.ID, "confirm", p.Fingerprint, "alice")
	require.NoError(t, err)
	f.sync(t, initial)
	require.NoError(t, f.flow.Execute(ctx, "app", p.ID))
	restored, err := f.rt.Read(ctx)
	require.NoError(t, err)
	require.Equal(t, rt.Stacks["app"].ID, restored.Stacks["app"].ID)
	next := f.pending(t)
	require.NotEqual(t, p.ID, next.ID)
	_, err = f.flow.Decide(ctx, "app", p.ID, "orphan", p.Fingerprint, "alice")
	require.ErrorIs(t, err, deletion.ErrConflict)
	_, err = f.flow.Decide(ctx, "app", next.ID, "orphan", next.Fingerprint, "alice")
	require.NoError(t, err)
	f.restart()
	f.sync(t, "[]")
	rows, err := f.flow.List(ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
	// A later stack with the same namespace has not adopted app_api.
	newPlan := f.pending(t)
	require.Len(t, newPlan.Resources, 1)
	assert.False(t, newPlan.Resources[0].Remove)
	f.live[0].ID = "replacement"
	review, err := f.flow.Review(ctx, "app", newPlan.ID)
	require.NoError(t, err)
	require.Len(t, review.Resources, 1)
	assert.True(t, review.Resources[0].Remove)
}

func TestFailureRequiresFreshRetry(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	p := f.pending(t)
	_, err := f.flow.Decide(ctx, "app", p.ID, "confirm", p.Fingerprint, "alice")
	require.NoError(t, err)
	f.services.EXPECT().Remove(gomock.Any(), "one").DoAndReturn(func(ctx context.Context, _ string) error {
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), 5*time.Second)
		return errors.New("sensitive diagnostic")
	})
	require.NoError(t, f.flow.Execute(ctx, "app", p.ID))
	f.restart()
	require.Empty(t, f.sync(t, "[]"))
	failed, err := f.flow.Review(ctx, "app", p.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", failed.Status)
	assert.Equal(t, "docker", failed.LastError)
	f.live[0].ID = "new"
	_, err = f.flow.Decide(ctx, "app", p.ID, "retry", failed.Fingerprint, "alice")
	require.ErrorIs(t, err, deletion.ErrConflict)
}

func TestSourceChangeAndLegacyIdentity(t *testing.T) {
	f := setup(t)
	require.NoError(t, f.rt.Update(t.Context(), func(rt *model.Runtime) { rt.Stacks["app"] = model.Stack{} }))
	f.sync(t, initial)
	rt, err := f.rt.Read(t.Context())
	require.NoError(t, err)
	require.Empty(t, rt.Stacks["app"].ID)
	f.cfg.Spec.GitOps.Git.Branch = "another"
	f.restart()
	f.sync(t, "[]")
	rows, err := f.flow.List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, rows)
}

func TestProposalDeletesOnlyExclusiveCompose(t *testing.T) {
	for _, tc := range []struct {
		name, doc string
		shared    bool
	}{
		{"last", initial + "other: keep # preserve\n", false},
		{"shared", "- {name: app, composeFile: app.yaml}\n- {name: second, composeFile: ./app.yaml}\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			ctx := t.Context()
			repo, err := gogit.PlainInit(f.dir, false)
			require.NoError(t, err)
			f.sync(t, tc.doc)
			tree, err := repo.Worktree()
			require.NoError(t, err)
			commit := func(value string) {
				require.NoError(
					t,
					os.WriteFile(
						filepath.Join(f.dir, "app.yaml"),
						[]byte("services: {api: {image: private, environment: [TOKEN="+value+"]}}"),
						0600,
					),
				)
				require.NoError(t, tree.AddWithOptions(&gogit.AddOptions{All: true}))
				_, err := tree.Commit(
					"base",
					&gogit.CommitOptions{Author: &object.Signature{Name: "test", Email: "test@example.org"}},
				)
				require.NoError(t, err)
			}
			commit("hidden")
			p, err := f.flow.Proposal(ctx, "app", "", "", "")
			require.NoError(t, err)
			require.NotContains(t, p.Diff, "hidden")
			commit("changed")
			_, err = f.flow.Proposal(ctx, "app", "branch", p.Fingerprint, "test")
			require.ErrorIs(t, err, deletion.ErrConflict)
			p, err = f.flow.Proposal(ctx, "app", "", "", "")
			require.NoError(t, err)
			result, err := f.flow.Proposal(ctx, "app", "branch", p.Fingerprint, "test")
			require.NoError(t, err)
			ref, err := repo.Reference(plumbing.NewBranchReferenceName(result.Branch), true)
			require.NoError(t, err)
			revision, err := repo.CommitObject(ref.Hash())
			require.NoError(t, err)
			file, err := revision.File("stacks.yaml")
			require.NoError(t, err)
			text, err := file.Contents()
			require.NoError(t, err)
			_, err = revision.File("app.yaml")
			if tc.shared {
				require.NoError(t, err)
				assert.Contains(t, text, "second")
			} else {
				require.Error(t, err)
				assert.Contains(t, text, "stacks: []")
				assert.Contains(t, text, "# preserve")
			}
			assert.NotContains(t, text, "name: app")
			rows, err := f.flow.List(ctx)
			require.NoError(t, err)
			assert.Empty(t, rows)
		})
	}
}

func TestPausedAndProtectedStack(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	p := f.pending(t)
	_, err := syncpause.NewRepository(f.db).Upsert(ctx, syncpause.Pause{Scope: syncpause.ScopeService, StackName: "app", ServiceName: "api"})
	require.NoError(t, err)
	f.live[0].Labels[labelsdict.ServiceSyncPolicyPruneLabelKey] = "false"
	blocked, err := f.flow.Review(ctx, "app", p.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"paused", "prune=false · app_api"}, blocked.Blockers)
	_, err = f.flow.Decide(ctx, "app", p.ID, "confirm", blocked.Fingerprint, "alice")
	require.ErrorIs(t, err, deletion.ErrConflict)
}

func TestInterruptedRemoval(t *testing.T) {
	for _, mode := range []string{"resume", "restore", "replacement", "unmanaged replacement"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			ctx := t.Context()
			second := f.live[0]
			second.ID, second.FullName = "two", "app_other"
			f.live = append(f.live, second)
			p := f.pending(t)
			rt, err := f.rt.Read(ctx)
			require.NoError(t, err)
			_, err = f.flow.Decide(ctx, "app", p.ID, "confirm", p.Fingerprint, "alice")
			require.NoError(t, err)
			run, cancel := context.WithCancel(ctx)
			defer cancel()
			f.services.EXPECT().Remove(gomock.Any(), "one").DoAndReturn(func(context.Context, string) error {
				f.live = f.live[1:]
				cancel()
				return nil
			})
			require.ErrorIs(t, f.flow.Execute(run, "app", p.ID), context.Canceled)
			f.restart()
			switch mode {
			case "resume":
				require.Len(t, f.sync(t, "[]"), 1)
				f.services.EXPECT().Remove(gomock.Any(), "two").DoAndReturn(func(context.Context, string) error {
					f.live = nil
					return nil
				})
			case "replacement", "unmanaged replacement":
				if mode == "unmanaged replacement" {
					f.live[0].Labels = nil
				}
				f.live[0].ID = "other"
				require.Len(t, f.sync(t, "[]"), 1)
			case "restore":
				require.Empty(t, f.sync(t, initial))
				restored, readErr := f.rt.Read(ctx)
				require.NoError(t, readErr)
				require.NotEmpty(t, restored.Stacks["app"].ID)
				require.NotEqual(t, rt.Stacks["app"].ID, restored.Stacks["app"].ID)
			}
			require.NoError(t, f.flow.Execute(ctx, "app", p.ID))
			rows, err := f.flow.List(ctx)
			require.NoError(t, err)
			if mode == "replacement" || mode == "unmanaged replacement" {
				require.Len(t, rows, 1)
				require.Equal(t, "failed", rows[0].Status)
				require.Equal(t, "changed", rows[0].LastError)
			} else {
				require.Empty(t, rows)
			}
		})
	}
}

func TestUnreadableSourceCannotAuthorizeRemoval(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	f.sync(t, initial)
	f.flow.BeginReload()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "stacks.yaml"), []byte("stacks: ["), 0600))
	_, err := f.cfg.Reload(f.dir)
	require.Error(t, err)
	rows, err := f.flow.List(ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
	f.sync(t, initial)
	pending := f.pending(t)
	_, err = f.flow.Decide(ctx, "app", pending.ID, "confirm", pending.Fingerprint, "alice")
	require.NoError(t, err)
	f.flow.BeginReload()
	require.NoError(t, f.flow.Execute(ctx, "app", pending.ID))
	_, err = f.flow.Review(ctx, "app", pending.ID)
	require.ErrorIs(t, err, deletion.ErrConflict)
}

func TestRemovalKeepsUnmanagedServicesAndIncludesInitJobs(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	f.live = append(f.live,
		swarm.StackService{ID: "external", FullName: "app_human", Labels: map[string]string{labelsdict.StackNamespace: "app"}},
		swarm.StackService{ID: "init", FullName: "job", Labels: map[string]string{
			labelsdict.InitJobStack: "app", labelsdict.InitJobName: "job", labelsdict.InitJobService: "api",
		}},
	)
	p := f.pending(t)
	require.Len(t, p.Resources, 3)
	_, err := f.flow.Decide(ctx, "app", p.ID, "confirm", p.Fingerprint, "alice")
	require.NoError(t, err)
	f.services.EXPECT().Remove(gomock.Any(), "init").DoAndReturn(func(context.Context, string) error {
		f.live = f.live[:2]
		return nil
	})
	f.services.EXPECT().Remove(gomock.Any(), "one").DoAndReturn(func(context.Context, string) error {
		f.live = f.live[1:]
		return nil
	})
	require.NoError(t, f.flow.Execute(ctx, "app", p.ID))
	require.Len(t, f.live, 1)
	require.Equal(t, "external", f.live[0].ID)
}

func confirmedNetwork(t *testing.T) (*fixture, deletion.Plan) {
	t.Helper()
	f := setup(t)
	ctx := t.Context()
	f.sync(t, initial)
	rt, err := f.rt.Read(ctx)
	require.NoError(t, err)
	lifecycle := deploymentcontroller.NewService(f.db, &dispatcher.NopDispatcher{})
	desired := compose.File{Digest: "unchanged", Compose: compose.Compose{Services: compose.Services{{Name: "api", Image: "api:1"}}}}
	attempt, err := lifecycle.StartIfChanged(ctx, "app", "base", desired, true, deploymentcontroller.StartOptions{StackID: rt.Stacks["app"].ID})
	require.NoError(t, err)
	require.NotNil(t, attempt)
	require.NoError(t, lifecycle.Complete(ctx, attempt.ID, deploymentcontroller.Completion{Outcome: deploymentcontroller.CompletionSucceeded}))
	f.networks = []swarm.Network{
		{ID: "net", Name: "app_default", Scope: "swarm", Labels: map[string]string{labelsdict.StackNamespace: "app"}},
		{ID: "unknown", Name: "app_other", Scope: "swarm", Labels: map[string]string{labelsdict.StackNamespace: "app"}},
	}
	p := f.pending(t)
	require.Len(t, p.Resources, 3)
	require.True(t, p.Resources[0].Remove)
	require.False(t, p.Resources[1].Remove)
	_, err = f.flow.Decide(ctx, "app", p.ID, "confirm", p.Fingerprint, "alice")
	require.NoError(t, err)
	return f, p
}

func TestNewConsumerInvalidatesNetworkApproval(t *testing.T) {
	f, p := confirmedNetwork(t)
	ctx := t.Context()
	f.live = append(f.live, swarm.StackService{ID: "consumer", FullName: "db",
		PreviousSpec: &dockerswarm.ServiceSpec{TaskTemplate: dockerswarm.TaskSpec{
			Networks: []dockerswarm.NetworkAttachmentConfig{{Target: "net"}},
		}},
	})
	require.NoError(t, f.flow.Execute(ctx, "app", p.ID))
	failed, err := f.flow.Review(ctx, "app", p.ID)
	require.NoError(t, err)
	require.Equal(t, "failed", failed.Status)
	require.Equal(t, "shared", failed.Resources[0].Reason)
	require.False(t, failed.Resources[0].Remove)
}

func TestAcceptedComposeProtectsNetworkBeforeFirstDeployment(t *testing.T) {
	for _, tc := range []struct {
		name, compose, reason string
	}{
		{"consumer", "services: {db: {image: db}}\nnetworks: {default: {external: true, name: app_default}}", "shared"},
		{"invalid", "services: [", "ambiguous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, p := confirmedNetwork(t)
			ctx := t.Context()
			f.git.EXPECT().ReadFile(gomock.Any(), "new", "consumer.yaml").
				Return([]byte(tc.compose), nil).AnyTimes()
			f.syncRevision(t, "new", "- {name: consumer, composeFile: consumer.yaml}")
			require.NoError(t, f.flow.Execute(ctx, "app", p.ID))
			failed, err := f.flow.Review(ctx, "app", p.ID)
			require.NoError(t, err)
			require.Equal(t, "failed", failed.Status)
			require.Equal(t, "changed", failed.LastError)
			require.Equal(t, tc.reason, failed.Resources[0].Reason)
			require.False(t, failed.Resources[0].Remove)
		})
	}
}

func TestDeletionRechecksChangesDuringInventory(t *testing.T) {
	for _, change := range []string{"restore", "pause", "prune", "ownership"} {
		t.Run(change, func(t *testing.T) {
			f := setup(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			p := f.pending(t)
			_, err := f.flow.Decide(ctx, "app", p.ID, "confirm", p.Fingerprint, "alice")
			require.NoError(t, err)
			started, release := make(chan struct{}), make(chan struct{})
			configs := swarm.NewMockConfigManager(gomock.NewController(t))
			f.sw.Configs = configs
			configs.EXPECT().List(gomock.Any(), gomock.Any()).DoAndReturn(
				func(ctx context.Context, _ swarm.ListConfigsFilter) ([]swarm.Config, error) {
					close(started)
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-release:
						return nil, nil
					}
				})
			done := make(chan error, 1)
			go func() { done <- f.flow.Execute(ctx, "app", p.ID) }()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			switch change {
			case "restore":
				f.syncRevision(t, "restored", initial)
			case "prune", "ownership":
				// Replace the live spec while the inventory still holds the old list.
				live := f.live[0]
				live.Labels = map[string]string{labelsdict.StackNamespace: "app"}
				if change == "prune" {
					live.Labels[labelsdict.ServiceManagedLabelKey] = "true"
					live.Labels[labelsdict.ServiceSyncPolicyPruneLabelKey] = "false"
				}
				f.live = []swarm.StackService{live}
			case "pause":
				_, err = syncpause.NewRepository(f.db).Upsert(ctx, syncpause.Pause{
					Scope: syncpause.ScopeService, StackName: "app", ServiceName: "api",
				})
				require.NoError(t, err)
			}
			close(release)
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			rows, err := f.flow.List(ctx)
			require.NoError(t, err)
			if change == "prune" || change == "ownership" {
				require.Len(t, rows, 1)
				require.Equal(t, "failed", rows[0].Status)
				require.Equal(t, "changed", rows[0].LastError)
			} else if change == "pause" {
				require.Len(t, rows, 1)
				require.Equal(t, "confirmed", rows[0].Status)
			} else {
				require.Empty(t, rows)
			}
		})
	}
}
