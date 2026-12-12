// Package aggregation assembles read-only projections over source modules.
package aggregation

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
)

// Module exposes shared projections for Assistant and future HTTP consumers.
type Module struct {
	// DeploymentTimeline aggregates deployment evidence without changing source state.
	DeploymentTimeline *deploymenttimeline.Builder
	// IncidentDossier correlates persisted alerts, deployments, and optional timelines without changing source state.
	IncidentDossier *incidentdossier.Builder
}

// NewModule wires source adapters. Journal is explicitly optional when the integration is disabled.
func NewModule(
	deployments incidentdossier.DeploymentReader,
	alerts incidentdossier.AlertReader,
	repository git.Repository,
	journal clusterdomain.JournalReader,
) *Module {
	timeline := deploymenttimeline.NewBuilder(deployments, gitReader{repository}, journal, time.Now)
	return &Module{
		DeploymentTimeline: timeline,
		IncidentDossier:    incidentdossier.NewBuilder(alerts, deployments, timeline, journal),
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
