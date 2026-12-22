package gitpull

import (
	"context"
	"log/slog"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
)

const (
	updateResultError    = "error"
	updateResultNoChange = "no_change"
	updateResultUpdated  = "updated"
)

// Puller pulls the configured Git repository and records every pull outcome.
type Puller struct {
	git        gitx.Repository
	monitor    *Monitor
	metrics    metrics.Git
	remote     string
	authType   config.GitAuthType
	repository string
}

// NewPuller creates a Puller for the repository described by spec.
func NewPuller(git gitx.Repository, monitor *Monitor, gitMetrics metrics.Git, spec config.GitSpec) *Puller {
	return &Puller{
		git:        git,
		monitor:    monitor,
		metrics:    gitMetrics,
		remote:     spec.Repository,
		authType:   spec.Auth.Type,
		repository: gitx.RepositoryIdentifier(spec.Repository),
	}
}

// Pull fetches the repository. The returned error is classified and free of credentials.
// Failures to record the outcome are logged and never fail the pull.
func (p *Puller) Pull(ctx context.Context, reason string) (gitx.PullResult, error) {
	result, err := p.git.Pull(ctx)
	observation := Observation{
		CompletedAt:   time.Now(),
		Result:        updateResultNoChange,
		Repository:    p.repository,
		TriggerReason: reason,
	}
	switch {
	case err != nil:
		err = gitx.ClassifyPullError(err, p.remote, p.authType)
		category, diagnostic := gitx.PullFailure(err)
		code := gitx.PullFailureCode(err)
		attributes := []any{
			slog.String("reason", reason),
			slog.String("repository", p.repository),
			slog.String("category", string(category)),
			slog.String("code", string(code)),
			slog.String("diagnostic", diagnostic),
		}
		if code == gitx.FailureCodePullFailed {
			attributes = append(attributes, slog.Any("error_types", gitx.PullFailureTypes(err)))
		}
		slog.ErrorContext(ctx, "git pull failed", attributes...)
		observation.Result = updateResultError
		observation.Failure = &Failure{Category: category, Code: code, Description: diagnostic}
		result = gitx.PullResult{}
	case result.Updated:
		observation.Result = updateResultUpdated
	}

	observation.Availability = gitx.RemoteAvailability(err)
	if persistErr := p.monitor.Observe(ctx, observation); persistErr != nil {
		slog.ErrorContext(ctx, "persist Git pull observation failed",
			slog.String("repository", p.repository), slog.Any("err", persistErr))
	}
	if err == nil {
		slog.InfoContext(ctx, "[controller] git synced", slog.Any("result", result))
	}
	p.metrics.RecordGitUpdate(p.repository, observation.Result)
	return result, err
}
