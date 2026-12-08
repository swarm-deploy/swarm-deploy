// Package aggregation assembles read-only projections over source modules.
package aggregation

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
)

// Module exposes shared projections for Assistant and future HTTP consumers.
type Module struct {
	// DeploymentTimeline aggregates deployment evidence without changing source state.
	DeploymentTimeline *deploymenttimeline.Builder
}

// NewModule wires source adapters. Journal is explicitly optional when the integration is disabled.
func NewModule(
	deployments deploymenttimeline.DeploymentReader, repository git.Repository, journal clusterdomain.JournalReader,
) *Module {
	return &Module{
		DeploymentTimeline: deploymenttimeline.NewBuilder(deployments, gitReader{repository}, journal, time.Now),
	}
}

type gitReader struct{ repository git.Repository }

func (r gitReader) Commit(ctx context.Context, hash string) (deploymenttimeline.GitCommit, error) {
	commit, err := r.repository.Show(ctx, hash)
	if err != nil {
		return deploymenttimeline.GitCommit{}, err
	}
	return deploymenttimeline.GitCommit{
		Author: commit.Author, AuthorEmail: commit.AuthorEmail, Message: commit.Message, Time: commit.Time,
	}, nil
}
