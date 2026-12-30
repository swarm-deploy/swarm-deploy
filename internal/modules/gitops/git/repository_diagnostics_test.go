package git

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
)

func TestGoGitRepositoryClassifiesMissingRemoteBranch(t *testing.T) {
	for _, operation := range []string{"clone", "pull"} {
		t.Run(operation, func(t *testing.T) {
			source, head := initSourceRepository(t)
			spec := config.GitSpec{Repository: source, Branch: head.Name().Short()}
			target := filepath.Join(t.TempDir(), "clone")
			var pullErr error
			if operation == "clone" {
				spec.Branch = "missing-branch"
				_, pullErr = NewGoGitRepository(t.Context(), spec, target)
			} else {
				repository, err := NewGoGitRepository(t.Context(), spec, target)
				require.NoError(t, err)
				remote, err := gogit.PlainOpen(source)
				require.NoError(t, err)
				replacement := plumbing.NewBranchReferenceName("replacement")
				require.NoError(t, remote.Storer.SetReference(plumbing.NewHashReference(replacement, head.Hash())))
				require.NoError(t, remote.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, replacement)))
				require.NoError(t, remote.Storer.RemoveReference(head.Name()))
				_, pullErr = repository.Pull(t.Context())
			}
			require.Error(t, pullErr)
			category, diagnostic := PullFailure(pullErr)
			assert.Equal(t, FailureOther, category)
			assert.Equal(t, FailureCodeReferenceNotFound, PullFailureCode(pullErr))
			assert.Equal(t, "Git reference was not found", diagnostic)
			assert.Nil(t, RemoteAvailability(pullErr))
		})
	}
}

func TestGoGitRepositoryClassifiesTLSProtocolAlert(t *testing.T) {
	server := httptest.NewTestServer(t, http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))
	// Force a real TLS alert before certificate verification: the default client
	// requires TLS 1.2 or newer and cannot negotiate with this server.
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}
	installGitClient(t, "https", server.Client())

	_, err := NewGoGitRepository(t.Context(), config.GitSpec{
		Repository: "https://git.invalid/repo.git", Branch: "main",
	}, filepath.Join(t.TempDir(), "clone"))
	require.Error(t, err)
	category, diagnostic := PullFailure(err)
	assert.Equal(t, FailureTLS, category)
	assert.Equal(t, FailureCodeTLS, PullFailureCode(err))
	assert.Equal(t, "Git repository TLS connection failed", diagnostic)
	availability := RemoteAvailability(err)
	require.NotNil(t, availability)
	assert.False(t, *availability)
}

func TestGoGitRepositoryLocalIndexEOFDoesNotMarkRemoteUnavailable(t *testing.T) {
	source, head := initSourceRepository(t)
	target := filepath.Join(t.TempDir(), "clone")
	spec := config.GitSpec{Repository: source, Branch: head.Name().Short()}
	_, err := NewGoGitRepository(t.Context(), spec, target)
	require.NoError(t, err)

	remote, err := gogit.PlainOpen(source)
	require.NoError(t, err)
	worktree, err := remote.Worktree()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(source, "README.md"), []byte("new revision"), 0o600))
	_, err = worktree.Add("README.md")
	require.NoError(t, err)
	_, err = worktree.Commit("next", &gogit.CommitOptions{
		Author: &object.Signature{Name: "test", Email: "test@example.com", When: time.Now()},
	})
	require.NoError(t, err)

	// Keep the index header and only part of its first entry, then reopen to
	// ensure that the on-disk corruption is observed instead of a cached index.
	require.NoError(t, os.Truncate(filepath.Join(target, ".git", "index"), 14))
	repository, err := NewGoGitRepository(t.Context(), spec, target)
	require.NoError(t, err)
	_, err = repository.repository.Storer.Index()
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)

	_, err = repository.Pull(t.Context())
	require.Error(t, err)
	category, diagnostic := PullFailure(err)
	assert.Equal(t, FailureOther, category)
	assert.Equal(t, FailureCodeLocalIndexRead, PullFailureCode(err))
	assert.Equal(t, localIndexReadDiagnostic, diagnostic)
	assert.Equal(t, []string{"*errors.errorString"}, PullFailureTypes(err))
	assert.Nil(t, RemoteAvailability(err), "local corruption must preserve the last remote observation")
}
