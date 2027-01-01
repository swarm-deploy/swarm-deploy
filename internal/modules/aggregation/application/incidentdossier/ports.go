// Package incidentdossier assembles read-only correlated incident evidence across alerts, deployments, and timelines.
package incidentdossier

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
)

//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=ports.go -destination=mock_ports_test.go -package=incidentdossier

// AlertReader reads persisted operational incidents without mutating alert state.
type AlertReader interface {
	// Find returns the matching incident or nil if absent.
	Find(ctx context.Context, filter alertdomain.FindFilter) (*alertdomain.Alert, error)
	// List returns persisted alerts matching filter.
	List(ctx context.Context, filter alertdomain.ListFilter) ([]alertdomain.Alert, error)
}

// DeploymentReader reads persisted desired-state deployments and attempts without mutation.
type DeploymentReader interface {
	// Get returns one deployment with its persisted execution attempts.
	Get(ctx context.Context, id string) (deploymentmodel.Deployment, error)
	// List returns paginated deployment summaries matching filter.
	List(ctx context.Context, filter deploymentmodel.ListFilter) (deploymentmodel.Page, error)
}

// TimelineBuilder builds a read-only chronological projection for one deployment.
type TimelineBuilder interface {
	// Build creates a chronological deployment timeline.
	Build(ctx context.Context, deploymentID string) (deploymenttimeline.DeploymentTimeline, error)
}

// NodeEventReader reuses Cluster's read contract for optional node-incident journal sampling.
type NodeEventReader interface {
	// SearchEvents reads one filtered journal page; errors are reported via sample status.
	SearchEvents(ctx context.Context, query clusterdomain.JournalQuery) (clusterdomain.JournalEventPage, error)
}
