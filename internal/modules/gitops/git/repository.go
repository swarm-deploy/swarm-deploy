package git

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"golang.org/x/net/proxy"
)

type GoGitRepository struct {
	path string

	branch      string
	pullTimeout time.Duration
	auth        transport.AuthMethod
	remote      string
	authType    config.GitAuthType

	// go-git mutates its object indexes during both reads and pulls.
	mu         chan struct{}
	repository *gogit.Repository
}

func NewRepository(spec config.GitSpec, path string) Repository {
	lp := NewLazyProxy(spec, path)

	tp, tracingEnabled := tracing.GetTracerProvider()
	if !tracingEnabled {
		return lp
	}

	return NewTraceableRepository(lp, tp)
}

func NewGoGitRepository(ctx context.Context, spec config.GitSpec, path string) (*GoGitRepository, error) {
	authMethod, err := resolveAuthMethod(spec.Auth)
	if err != nil {
		return nil, ClassifyPullError(err, spec.Repository, spec.Auth.Type)
	}

	repo, err := openRepository(ctx, path, spec.Repository, spec.Branch, authMethod)
	if err != nil {
		return nil, ClassifyPullError(err, spec.Repository, spec.Auth.Type)
	}

	return &GoGitRepository{
		path:        path,
		branch:      spec.Branch,
		pullTimeout: gitPullTimeout(spec),
		auth:        authMethod,
		remote:      spec.Repository,
		authType:    spec.Auth.Type,
		repository:  repo,
		mu:          make(chan struct{}, 1),
	}, nil
}

func gitPullTimeout(spec config.GitSpec) time.Duration {
	if timeout := spec.Pull.Timeout.Value; timeout > 0 {
		return timeout
	}
	return config.DefaultGitPullTimeout
}

// go-git v5.17.0 uses a background context for SSH dialing and does not
// enforce its dial timeout during the SSH handshake. A socket deadline also
// bounds the handshake so a stalled server cannot hold lazy initialization.
const sshDeadlineProxyScheme = "swarm-deploy-ssh-deadline"

func init() {
	proxy.RegisterDialerType(sshDeadlineProxyScheme, func(u *url.URL, forward proxy.Dialer) (proxy.Dialer, error) {
		nanos, err := strconv.ParseInt(u.Query().Get("deadline"), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid SSH connection deadline: %w", err)
		}
		base, ok := forward.(proxy.ContextDialer)
		if !ok {
			return nil, errors.New("SSH proxy does not support context-aware dialing")
		}
		return sshDeadlineDialer{base: base, deadline: time.Unix(0, nanos)}, nil
	})
}

type sshDeadlineDialer struct {
	base     proxy.ContextDialer
	deadline time.Time
}

func (d sshDeadlineDialer) Dial(network, addr string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, addr)
}

func (d sshDeadlineDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithDeadline(ctx, d.deadline)
	defer cancel()
	conn, err := d.base.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	if deadlineErr := conn.SetDeadline(d.deadline); deadlineErr != nil {
		_ = conn.Close()
		return nil, deadlineErr
	}
	return conn, nil
}

func sshDeadlineProxyOptions(ctx context.Context, remote string) transport.ProxyOptions {
	deadline, ok := ctx.Deadline()
	if !ok || !isSSHRemote(remote) {
		return transport.ProxyOptions{}
	}
	return transport.ProxyOptions{URL: fmt.Sprintf(
		"%s://direct?deadline=%d", sshDeadlineProxyScheme, deadline.UnixNano(),
	)}
}

// repositoryLockTimeoutDiagnostic reports a pull that timed out before it could access the local repository.
const repositoryLockTimeoutDiagnostic = "Timed out waiting for access to the local Git repository"

// acquire serializes go-git access but lets callers abandon a lock wait when canceled.
func (r *GoGitRepository) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case r.mu <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-r.mu
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *GoGitRepository) release() { <-r.mu }

func (r *GoGitRepository) WorkingDir() string {
	return r.path
}

func (r *GoGitRepository) ReadFile(ctx context.Context, revision, path string) ([]byte, error) {
	if err := r.acquire(ctx); err != nil {
		return nil, err
	}
	defer r.release()
	hash, err := hex.DecodeString(revision)
	if err != nil || len(hash) != len(plumbing.ZeroHash) {
		return nil, errors.New("revision must be a full Git commit hash")
	}
	commit, err := r.repository.CommitObject(plumbing.Hash(hash))
	if err != nil {
		return nil, fmt.Errorf("find commit %q: %w", revision, err)
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("resolve tree of %s: %w", revision, err)
	}
	blobHash, err := r.resolveRevisionFile(tree, path)
	if err != nil {
		return nil, fmt.Errorf("read repository file %q at %s: %w", path, revision, err)
	}
	content, err := r.readBlob(blobHash)
	if err != nil {
		return nil, fmt.Errorf("read repository file %q at %s: %w", path, revision, err)
	}

	return content, nil
}

func (r *GoGitRepository) Pull(ctx context.Context) (PullResult, error) {
	ctx, cancel := context.WithTimeout(ctx, r.pullTimeout)
	defer cancel()
	if err := r.acquire(ctx); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			// Local lock contention, not the remote: report it as such instead of a network timeout.
			return PullResult{}, &PullError{
				category: FailureOther, code: FailureCodeRepositoryLock, diagnostic: repositoryLockTimeoutDiagnostic,
			}
		}
		return PullResult{}, ClassifyPullError(fmt.Errorf("wait for repository access: %w", err), r.remote, r.authType)
	}
	defer r.release()

	worktree, err := r.repository.Worktree()
	if err != nil {
		return PullResult{}, newLocalPullError(FailureCodeLocalWorktreeOpen, localWorktreeOpenDiagnostic, err)
	}

	previousHash, err := r.head()
	if err != nil {
		return PullResult{}, newLocalPullError(FailureCodeLocalHeadRead, localHeadReadDiagnostic, err)
	}
	if _, err = r.repository.Storer.Index(); err != nil {
		return PullResult{}, newLocalPullError(FailureCodeLocalIndexRead, localIndexReadDiagnostic, err)
	}

	err = worktree.PullContext(ctx, &gogit.PullOptions{
		RemoteName:    "origin",
		RemoteURL:     r.remote,
		SingleBranch:  true,
		ReferenceName: plumbing.NewBranchReferenceName(r.branch),
		Auth:          r.auth,
		Force:         true,
		ProxyOptions:  sshDeadlineProxyOptions(ctx, r.remote),
	})
	if err != nil && !errors.Is(err, gogit.NoErrAlreadyUpToDate) {
		return PullResult{}, ClassifyPullError(fmt.Errorf("git pull: %w", err), r.remote, r.authType)
	}

	newHash, err := r.head()
	if err != nil {
		return PullResult{}, newLocalPullError(FailureCodeLocalHeadRead, localHeadReadDiagnostic, err)
	}

	return PullResult{
		OldRevision: previousHash,
		NewRevision: newHash,
		Updated:     previousHash != newHash,
	}, nil
}

func (r *GoGitRepository) Head(ctx context.Context) (string, error) {
	if err := r.acquire(ctx); err != nil {
		return "", err
	}
	defer r.release()

	return r.head()
}

func (r *GoGitRepository) head() (string, error) {
	headRef, err := r.repository.Head()
	if err != nil {
		return "", err
	}

	return headRef.Hash().String(), nil
}

func (r *GoGitRepository) List(ctx context.Context, limit int) ([]CommitMeta, error) {
	if err := r.acquire(ctx); err != nil {
		return nil, err
	}
	defer r.release()

	if limit <= 0 {
		return nil, errors.New("limit must be > 0")
	}

	headRef, err := r.repository.Head()
	if err != nil {
		return nil, fmt.Errorf("resolve head: %w", err)
	}

	commitIterator, err := r.repository.Log(&gogit.LogOptions{
		From: headRef.Hash(),
	})
	if err != nil {
		return nil, fmt.Errorf("read commit log: %w", err)
	}
	defer commitIterator.Close()

	commits := make([]CommitMeta, 0, limit)
	for len(commits) < limit {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		commit, nextErr := commitIterator.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return nil, fmt.Errorf("iterate commit log: %w", nextErr)
		}

		commits = append(commits, CommitMeta{
			Hash:        commit.Hash.String(),
			Message:     strings.TrimSpace(commit.Message),
			Author:      commit.Author.Name,
			AuthorEmail: commit.Author.Email,
			Time:        commit.Author.When,
		})
	}

	return commits, nil
}

func (r *GoGitRepository) Diff(ctx context.Context, oldRevision string, newRevision string) ([]CommitFileDiff, error) {
	if err := r.acquire(ctx); err != nil {
		return nil, err
	}
	defer r.release()

	if oldRevision == "" {
		return nil, errors.New("old revision is required")
	}

	if newRevision == "" {
		return nil, errors.New("new revision is required")
	}

	if oldRevision == newRevision {
		return nil, nil
	}

	oldCommit, err := r.repository.CommitObject(plumbing.NewHash(oldRevision))
	if err != nil {
		return nil, fmt.Errorf("find old revision %q: %w", oldRevision, err)
	}

	newCommit, err := r.repository.CommitObject(plumbing.NewHash(newRevision))
	if err != nil {
		return nil, fmt.Errorf("find new revision %q: %w", newRevision, err)
	}

	oldTree, err := oldCommit.Tree()
	if err != nil {
		return nil, fmt.Errorf("resolve old revision tree: %w", err)
	}

	newTree, err := newCommit.Tree()
	if err != nil {
		return nil, fmt.Errorf("resolve new revision tree: %w", err)
	}

	fileDiffs, err := buildFileDiffsBetweenTrees(ctx, oldTree, newTree)
	if err != nil {
		return nil, fmt.Errorf("build diff between revisions %q..%q: %w", oldRevision, newRevision, err)
	}

	return fileDiffs, nil
}

func (r *GoGitRepository) Show(ctx context.Context, commitHash string) (Commit, error) {
	if err := r.acquire(ctx); err != nil {
		return Commit{}, err
	}
	defer r.release()

	trimmedHash := strings.TrimSpace(commitHash)
	if trimmedHash == "" {
		return Commit{}, errors.New("commit hash is required")
	}

	commit, err := r.repository.CommitObject(plumbing.NewHash(trimmedHash))
	if err != nil {
		return Commit{}, fmt.Errorf("find commit %q: %w", trimmedHash, err)
	}

	fileDiffs, err := buildCommitFileDiffs(ctx, commit)
	if err != nil {
		return Commit{}, fmt.Errorf("build commit %q file diff: %w", trimmedHash, err)
	}

	return Commit{
		Author:      commit.Author.Name,
		AuthorEmail: commit.Author.Email,
		Message:     strings.TrimSpace(commit.Message),
		Time:        commit.Author.When,
		Files:       fileDiffs,
	}, nil
}

func buildCommitFileDiffs(ctx context.Context, commit *object.Commit) ([]CommitFileDiff, error) {
	commitTree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("resolve commit tree: %w", err)
	}

	var parentTree *object.Tree
	if commit.NumParents() > 0 {
		parentCommit, parentCommitErr := commit.Parent(0)
		if parentCommitErr != nil {
			return nil, fmt.Errorf("resolve parent commit: %w", parentCommitErr)
		}

		parentTree, err = parentCommit.Tree()
		if err != nil {
			return nil, fmt.Errorf("resolve parent tree: %w", err)
		}
	}

	return buildFileDiffsBetweenTrees(ctx, parentTree, commitTree)
}

func buildFileDiffsBetweenTrees(
	ctx context.Context,
	oldTree *object.Tree,
	newTree *object.Tree,
) ([]CommitFileDiff, error) {
	changes, err := object.DiffTreeWithOptions(ctx, oldTree, newTree, object.DefaultDiffTreeOptions)
	if err != nil {
		return nil, fmt.Errorf("diff trees: %w", err)
	}

	sort.Slice(changes, func(i, j int) bool {
		return changedPath(changes[i]) < changedPath(changes[j])
	})

	diffs := make([]CommitFileDiff, 0, len(changes))
	for _, change := range changes {
		fileDiff, fileDiffErr := buildCommitFileDiff(ctx, change)
		if fileDiffErr != nil {
			return nil, fileDiffErr
		}
		diffs = append(diffs, fileDiff)
	}

	return diffs, nil
}

func changedPath(change *object.Change) string {
	if change.To.Name != "" {
		return change.To.Name
	}
	return change.From.Name
}

func buildCommitFileDiff(ctx context.Context, change *object.Change) (CommitFileDiff, error) {
	fromFile, toFile, err := change.Files()
	if err != nil {
		return CommitFileDiff{}, fmt.Errorf("read changed files: %w", err)
	}

	oldContent, err := readTextFileContent(fromFile)
	if err != nil {
		return CommitFileDiff{}, fmt.Errorf("read old file content: %w", err)
	}

	newContent, err := readTextFileContent(toFile)
	if err != nil {
		return CommitFileDiff{}, fmt.Errorf("read new file content: %w", err)
	}

	patch, err := change.PatchContext(ctx)
	if err != nil {
		return CommitFileDiff{}, fmt.Errorf("build file patch: %w", err)
	}

	return CommitFileDiff{
		OldPath:    strings.TrimSpace(change.From.Name),
		NewPath:    strings.TrimSpace(change.To.Name),
		OldContent: oldContent,
		NewContent: newContent,
		Patch:      patch.String(),
	}, nil
}

func readTextFileContent(file *object.File) (string, error) {
	if file == nil {
		return "", nil
	}

	isBinary, err := file.IsBinary()
	if err != nil {
		return "", err
	}
	if isBinary {
		return "", nil
	}

	content, err := file.Contents()
	if err != nil {
		return "", err
	}

	return content, nil
}

func openRepository(
	ctx context.Context,
	path string,
	url string,
	branch string,
	auth transport.AuthMethod,
) (*gogit.Repository, error) {
	repo, err := gogit.PlainOpen(path)
	if err == nil {
		if validateErr := validateOrigin(repo, url); validateErr != nil {
			return nil, validateErr
		}
		return repo, nil
	}
	if !errors.Is(err, gogit.ErrRepositoryNotExists) {
		return nil, newLocalPullError(FailureCodeLocalRepositoryOpen, localRepositoryOpenDiagnostic, err)
	}

	if err = os.MkdirAll(path, 0o755); err != nil {
		return nil, newLocalPullError(FailureCodeLocalRepositoryOpen, localRepositoryOpenDiagnostic, err)
	}

	repo, err = gogit.PlainCloneContext(ctx, path, false, &gogit.CloneOptions{
		URL:           url,
		Auth:          auth,
		SingleBranch:  true,
		ReferenceName: plumbing.NewBranchReferenceName(branch),
		ProxyOptions:  sshDeadlineProxyOptions(ctx, url),
	})
	if err != nil {
		return nil, fmt.Errorf("git clone: %w", err)
	}

	return repo, nil
}

func validateOrigin(repository *gogit.Repository, configured string) error {
	remote, err := repository.Remote("origin")
	if err != nil {
		return &PullError{
			category: FailureOther, code: FailureCodeOriginMissing,
			diagnostic: "Local Git repository has no origin remote",
		}
	}
	urls := remote.Config().URLs
	if len(urls) == 0 || RepositoryIdentifier(urls[0]) != RepositoryIdentifier(configured) {
		return &PullError{
			category:   FailureOther,
			code:       FailureCodeOriginMismatch,
			diagnostic: "Local Git repository origin does not match the configured repository",
		}
	}
	return nil
}

func resolveAuthMethod(auth config.GitAuthSpec) (transport.AuthMethod, error) {
	switch auth.Type {
	case "", config.GitAuthTypeNone:
		//nolint:nilnil // nil auth method explicitly means anonymous access for go-git.
		return nil, nil
	case config.GitAuthTypeHTTP:
		password := auth.HTTP.ResolvePassword()
		username := auth.HTTP.ResolveUsername()
		if username == "" || password == "" {
			return nil, fmt.Errorf("%w: http auth requires username+passwordPath or tokenPath",
				errAuthenticationConfiguration)
		}
		return &githttp.BasicAuth{
			Username: username,
			Password: password,
		}, nil
	case config.GitAuthTypeSSH:
		return buildSSHAuthMethod(auth.SSH)
	default:
		return nil, fmt.Errorf("unsupported git auth type: %s", auth.Type)
	}
}

func buildSSHAuthMethod(auth config.GitSSHAuthSpec) (transport.AuthMethod, error) {
	user := auth.User
	if user == "" {
		user = "git"
	}

	var (
		pk     *gitssh.PublicKeys
		keyErr error
	)

	if auth.PrivateKeyPath != "" {
		pk, keyErr = gitssh.NewPublicKeysFromFile(user, auth.PrivateKeyPath, string(auth.Passphrase.Content))
		if keyErr != nil {
			return nil, fmt.Errorf("%w: read ssh private key from file", errAuthenticationConfiguration)
		}
	} else {
		return nil, fmt.Errorf("%w: ssh auth requires privateKeyPath", errAuthenticationConfiguration)
	}

	if auth.InsecureIgnoreHostKey {
		pk.HostKeyCallbackHelper = gitssh.HostKeyCallbackHelper{
			//nolint:gosec // This mode is explicitly requested by configuration for legacy/private infrastructures.
			HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		}
		return pk, nil
	}

	if auth.KnownHostsPath != "" {
		callback, callbackErr := knownhosts.New(auth.KnownHostsPath)
		if callbackErr != nil {
			return nil, fmt.Errorf("%w: build known_hosts callback", errSSHHostVerification)
		}
		pk.HostKeyCallbackHelper = gitssh.HostKeyCallbackHelper{
			HostKeyCallback: callback,
		}
	}

	return pk, nil
}
