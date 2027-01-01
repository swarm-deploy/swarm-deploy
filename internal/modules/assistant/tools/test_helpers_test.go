package tools

import (
	"context"
	"testing"
	"time"

	"go.uber.org/mock/gomock"

	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/differ"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/differ/diff"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/registry"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

type fakeSyncControl struct {
	queued bool
	called int
}

func (f *fakeSyncControl) Manual(_ context.Context) bool {
	f.called++

	return f.queued
}

func nodeStore(t *testing.T, nodes []clusterdomain.Node) *MockNodesReader {
	t.Helper()
	store := NewMockNodesReader(gomock.NewController(t))
	store.EXPECT().ReadAll(gomock.Any()).Return(nodes, nil).AnyTimes()
	return store
}

type fakePluginReader struct {
	plugins []swarm.Plugin
	err     error
	called  int
}

func (f *fakePluginReader) List(_ context.Context) ([]swarm.Plugin, error) {
	f.called++
	if f.err != nil {
		return nil, f.err
	}

	out := make([]swarm.Plugin, len(f.plugins))
	copy(out, f.plugins)

	return out, nil
}

func serviceStore(t *testing.T, filter servicedomain.ListFilter, services []servicedomain.Info) *MockServicesReader {
	t.Helper()
	store := NewMockServicesReader(gomock.NewController(t))
	store.EXPECT().List(gomock.Any(), filter).Return(services, nil).AnyTimes()
	return store
}

type fakeImageVersionResolver struct {
	version registry.ImageVersion
	err     error
	called  int
	image   string
}

func (f *fakeImageVersionResolver) ResolveActualVersion(
	_ context.Context,
	image string,
) (registry.ImageVersion, error) {
	f.called++
	f.image = image

	if f.err != nil {
		return registry.ImageVersion{}, f.err
	}

	return f.version, nil
}

type fakeGitRepository struct {
	commit  gitx.Commit
	commits []gitx.CommitMeta
	err     error

	showCalled int
	showHash   string

	listCalled int
	listLimit  int
}

func (f *fakeGitRepository) Show(_ context.Context, hash string) (gitx.Commit, error) {
	f.showCalled++
	f.showHash = hash
	if f.err != nil {
		return gitx.Commit{}, f.err
	}

	return f.commit, nil
}

func (f *fakeGitRepository) List(_ context.Context, limit int) ([]gitx.CommitMeta, error) {
	f.listCalled++
	f.listLimit = limit
	if f.err != nil {
		return nil, f.err
	}

	out := make([]gitx.CommitMeta, len(f.commits))
	copy(out, f.commits)

	return out, nil
}

type fakeCommitDiffer struct {
	diff         diff.Diff
	err          error
	called       int
	composeFiles []differ.ComposeFile
}

func (f *fakeCommitDiffer) Compare(composeFiles []differ.ComposeFile) (diff.Diff, error) {
	f.called++
	f.composeFiles = make([]differ.ComposeFile, len(composeFiles))
	copy(f.composeFiles, composeFiles)

	if f.err != nil {
		return diff.Diff{}, f.err
	}

	return f.diff, nil
}

func defaultCommitTime() time.Time {
	return time.Date(2026, time.March, 27, 0, 0, 0, 0, time.UTC)
}
