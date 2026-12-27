package deletion

import (
	"os"
	"path/filepath"
	"testing"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/githosting"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
)

func TestPublishedBranchSurvivesHostingFailure(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	remote, err := gogit.PlainInit(dir, false)
	require.NoError(t, err)
	tree, err := remote.Worktree()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte("- {name: app, composeFile: app.yaml}"), 0600))
	_, err = tree.Add("stacks.yaml")
	require.NoError(t, err)
	_, err = tree.Commit("start", &gogit.CommitOptions{Author: &object.Signature{Name: "test", Email: "test@example.org"}})
	require.NoError(t, err)
	write := config.GitSpec{Repository: dir, Branch: "master"}
	file, err := git.OpenProposalFile(ctx, write, t.TempDir(), "stacks.yaml")
	require.NoError(t, err)
	defer file.Close(ctx)
	// The provider rejects an incomplete repository path locally, before any HTTP request.
	repo, hosting, err := githosting.ResolvePushRepository("https://github.com/incomplete", "unused")
	require.NoError(t, err)
	require.NotNil(t, hosting)
	result, err := publish(ctx, Plan{Stack: "app", Files: []string{"stacks.yaml"}}, file, []byte("[]"), "pull_request", "alice", write, repo, hosting)
	require.NoError(t, err)
	require.Equal(t, "pr_failed", result.LastError)
	require.NotEmpty(t, result.Branch)
	require.Empty(t, result.PullRequestURL)
	_, err = remote.Reference(plumbing.NewBranchReferenceName(result.Branch), true)
	require.NoError(t, err)
}

func TestAmbiguousComposeIsRetained(t *testing.T) {
	for _, raw := range []string{
		"services: {}\nconfigs: {one: {file: ../app.yml}}",
		"services: {api: {env_file: ../app.yml}}",
		"services: {api: {volumes: ['../app.yml:/etc/data']}}",
		"other: document",
		"services: {}\n---\nservices: {}",
		"services: [",
	} {
		require.True(t, referencesFile([]byte(raw), "other/app.yml", "app.yml"), raw)
	}
}

func TestComposeBelowBindMountIsRetained(t *testing.T) {
	for _, mount := range []string{
		"'../manifests:/etc/manifests:ro'",
		"{type: bind, source: ../manifests, target: /etc/manifests}",
		"'..:/repo'",
	} {
		raw := []byte("services: {api: {volumes: [" + mount + "]}}")
		require.True(t, referencesFile(raw, "ops/api.yaml", "manifests/app.yaml"), mount)
	}
	for _, mount := range []string{"'../manifest:/etc/data'", "'manifests:/etc/data'", "'./other:/etc/data'"} {
		raw := []byte("services: {api: {volumes: [" + mount + "]}}")
		require.False(t, referencesFile(raw, "ops/api.yaml", "manifests/app.yaml"), mount)
	}
}
