package preparation

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	gogit "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	eventbus "github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func TestLoadPinsAllComposeSourcesToTheRequestedCommit(t *testing.T) {
	dir := t.TempDir()
	repo, err := gogit.PlainInit(dir, false)
	require.NoError(t, err)
	_, err = repo.CreateRemote(&gitconfig.RemoteConfig{Name: "origin", URLs: []string{dir}})
	require.NoError(t, err)
	worktree, err := repo.Worktree()
	require.NoError(t, err)

	outside := t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "escape")))
	require.NoError(t, os.Symlink("shared/deep", filepath.Join(dir, "inside")))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "shared", "deep"), 0o700))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "stacks"), 0o700))

	write := func(path, value string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(dir, path), []byte(value), 0o600))
	}
	commit := func() string {
		t.Helper()
		_, addErr := worktree.Add(".")
		require.NoError(t, addErr)
		hash, commitErr := worktree.Commit("stack sources", &gogit.CommitOptions{Author: &object.Signature{Name: "test"}})
		require.NoError(t, commitErr)
		return hash.String()
	}
	manifest := `services:
  api:
    image: example/api:old
    env_file: ../inside/../api.env
    volumes: [./data:/data]
configs:
  config:
    file: ../shared/config
secrets:
  token:
    file: ../shared/secret
`
	write("stacks/app.yaml", manifest)
	write("shared/api.env", "VALUE=old\n")
	write("shared/config", "old config")
	write("shared/secret", "old secret")
	write("shared/deep/keep", "keep")
	old := commit()

	write("stacks/app.yaml", "services:\n  api:\n    image: example/api:new\n")
	write("shared/api.env", "VALUE=new\n")
	write("shared/config", "new config")
	write("shared/secret", "new secret")
	for name, source := range map[string]string{
		"absolute-env":             "services:\n  api:\n    image: alpine\n    env_file: " + outside + "/data\n",
		"config-symlink-traversal": "configs:\n  app:\n    file: ../escape/../shared/config\n",
		"secret-traversal":         "secrets:\n  token:\n    file: ../../data\n",
	} {
		write("stacks/"+name+".yaml", source)
	}
	current := commit()

	repository, err := gitx.NewGoGitRepository(t.Context(), config.GitSpec{Repository: dir}, dir)
	require.NoError(t, err)
	preparer := New(&config.Config{}, repository, nil)

	stack := config.StackSpec{Name: "app", ComposeFile: "stacks/app.yaml"}
	loaded, err := preparer.Load(t.Context(), stack, old)
	require.NoError(t, err)
	service := loaded.Compose.Services[0]
	require.Equal(t, "example/api:old", service.Image)
	require.Equal(t, "old", service.EnvFiles[0].Variables["VALUE"])
	require.Equal(t, []byte("old config"), loaded.Compose.Configs["config"].Data)
	require.Equal(t, []byte("old secret"), loaded.Compose.Secrets["token"].Data)
	require.Equal(t, "stacks/app.yaml", loaded.SourcePath)
	prepared, err := preparer.Prepare(t.Context(), Request{Stack: stack, Desired: loaded})
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "stacks", "data"), prepared.Compose.Services[0].Volumes.Volumes[0].Source)

	for _, name := range []string{"absolute-env", "config-symlink-traversal", "secret-traversal"} {
		t.Run(name, func(t *testing.T) {
			_, err := preparer.Load(t.Context(), config.StackSpec{ComposeFile: "stacks/" + name + ".yaml"}, current)
			require.ErrorContains(t, err, "path escapes the repository")
		})
	}
}

func TestServiceHistoryRetainsRevisionPinnedComposeAfterMove(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	repo, err := gogit.PlainInit(dir, false)
	require.NoError(t, err)
	_, err = repo.CreateRemote(&gitconfig.RemoteConfig{Name: "origin", URLs: []string{dir}})
	require.NoError(t, err)
	worktree, err := repo.Worktree()
	require.NoError(t, err)
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	commit := func(message string) string {
		t.Helper()
		_, addErr := worktree.Add(".")
		require.NoError(t, addErr)
		hash, commitErr := worktree.Commit(message, &gogit.CommitOptions{Author: &object.Signature{Name: "test"}})
		require.NoError(t, commitErr)
		return hash.String()
	}

	const oldPath, newPath = "applications/web.yaml", "stacks/web/compose.yaml"
	const initial = `services:
  api:
    image: example/api:stable
  worker:
    image: example/worker:stable
`
	const changed = `services:
  api:
    image: example/api:stable
    environment: {MODE: production}
  worker:
    image: example/worker:stable
`
	write(oldPath, initial)
	serviceCommit := commit("introduce services")
	write("README.md", "unrelated change")
	snapshotCommit := commit("update documentation")
	write(oldPath, changed)
	beforeMove := commit("update api environment")
	_, err = worktree.Remove(oldPath)
	require.NoError(t, err)
	write(newPath, changed)
	afterMove := commit("move Compose manifest")

	repository, err := gitx.NewGoGitRepository(ctx, config.GitSpec{Repository: dir}, dir)
	require.NoError(t, err)
	preparer := New(&config.Config{}, repository, nil)
	load := func(revision, path string) compose.File {
		t.Helper()
		stack := config.StackSpec{Name: "web", ComposeFile: path}
		file, loadErr := preparer.Load(ctx, stack, revision)
		require.NoError(t, loadErr)
		assert.Equal(t, filepath.Join(dir, path), file.Path)
		assert.Equal(t, path, file.SourcePath)
		file, loadErr = preparer.Prepare(ctx, Request{Stack: stack, Desired: file})
		require.NoError(t, loadErr)
		return *file
	}
	dbDir := t.TempDir()
	db, err := storage.OpenSQLite(ctx, dbDir)
	require.NoError(t, err)
	lifecycle := deploymentcontroller.NewService(db, eventbus.NewOutboxDispatcher(outbox.New(db)))
	first, err := lifecycle.StartIfChanged(ctx, "web", snapshotCommit, load(snapshotCommit, oldPath), true,
		deploymentcontroller.StartOptions{TargetServices: []string{"api"}, ServiceCommits: map[string]string{"api": serviceCommit}})
	require.NoError(t, err)
	require.NotNil(t, first)
	firstDigest := "sha256:" + strings.Repeat("a", 64)
	secondDigest := "sha256:" + strings.Repeat("b", 64)
	require.NoError(t, lifecycle.Complete(ctx, first.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionSucceeded, ImageDigests: map[string]string{"api": firstDigest},
	}))

	failed, err := lifecycle.StartIfChanged(ctx, "web", beforeMove, load(beforeMove, oldPath), true,
		deploymentcontroller.StartOptions{TargetServices: []string{"worker"}, ServiceCommits: map[string]string{"worker": serviceCommit}})
	require.NoError(t, err)
	require.NotNil(t, failed)
	require.NoError(t, lifecycle.Complete(ctx, failed.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionApplyFailed, ImageDigests: map[string]string{"worker": firstDigest},
	}))

	moved := load(afterMove, newPath)
	retry, err := lifecycle.StartIfChanged(ctx, "web", afterMove, moved, false, deploymentcontroller.StartOptions{
		ManualRetry: true, TargetServices: []string{"api"}, ServiceCommits: map[string]string{"api": beforeMove},
	})
	require.NoError(t, err)
	require.NotNil(t, retry)
	require.Equal(t, failed.DeploymentID, retry.DeploymentID)
	require.NoError(t, lifecycle.Complete(ctx, retry.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionSucceeded, ImageDigests: map[string]string{"api": secondDigest},
	}))

	unchanged, err := lifecycle.StartIfChanged(ctx, "web", beforeMove, load(beforeMove, oldPath), true,
		deploymentcontroller.StartOptions{TargetServices: []string{"api"}})
	require.NoError(t, err)
	require.Nil(t, unchanged, "path metadata alone does not deploy an already applied service")

	require.NoError(t, db.Close())
	reopened, err := storage.OpenSQLite(ctx, dbDir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Close()) })
	store := deploymentstore.NewStore(reopened)

	snapshot, err := store.Snapshot(ctx, failed.DeploymentID)
	require.NoError(t, err)
	assert.Equal(t, oldPath, snapshot.SourceComposePath)
	for _, id := range []string{first.ID, failed.ID, retry.ID} {
		stored, getErr := store.GetAttempt(ctx, id)
		require.NoError(t, getErr)
		switch id {
		case first.ID:
			assert.Nil(t, stored.ComposeSource, "the initial attempt uses the snapshot source")
			assert.Equal(t, map[string]string{"api": firstDigest}, stored.ImageDigests)
		case failed.ID:
			assert.Nil(t, stored.ImageDigests, "a failed attempt does not record digest evidence")
		case retry.ID:
			assert.Equal(t, &deploymentmodel.ComposeSource{Commit: afterMove, Path: newPath}, stored.ComposeSource)
			assert.Equal(t, map[string]string{"api": secondDigest}, stored.ImageDigests)
		}
	}

	api, err := store.ListServiceDeployments(ctx, "web", "api", 10)
	require.NoError(t, err)
	require.Len(t, api, 2)
	worker, err := store.ListServiceDeployments(ctx, "web", "worker", 10)
	require.NoError(t, err)
	require.Len(t, worker, 1)
	for _, tc := range []struct {
		entry                          deploymentmodel.ServiceDeployment
		attempt, commit, digest, image string
		sourceCommit, path, content    string
	}{
		{api[0], retry.ID, beforeMove, secondDigest, "example/api:stable", afterMove, newPath, changed},
		{api[1], first.ID, serviceCommit, firstDigest, "example/api:stable", snapshotCommit, oldPath, initial},
		{worker[0], failed.ID, serviceCommit, "", "example/worker:stable", beforeMove, oldPath, changed},
	} {
		assert.Equal(t, tc.attempt, tc.entry.AttemptID)
		assert.Equal(t, tc.commit, tc.entry.Commit)
		assert.Equal(t, tc.digest, tc.entry.ImageDigest)
		assert.Equal(t, tc.image, tc.entry.Image)
		require.Equal(t, &deploymentmodel.ComposeSource{Commit: tc.sourceCommit, Path: tc.path}, tc.entry.ComposeSource)
		content, readErr := repository.ReadFile(ctx, tc.entry.ComposeSource.Commit, tc.entry.ComposeSource.Path)
		require.NoError(t, readErr)
		assert.Equal(t, tc.content, string(content))
	}
	_, err = repository.ReadFile(ctx, api[0].Commit, api[0].ComposeSource.Path)
	require.Error(t, err, "the service revision predates the file at the new path")
}
