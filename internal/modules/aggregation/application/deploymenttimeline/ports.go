package deploymenttimeline

import (
	"context"
	"time"

	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
)

//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=ports.go -destination=mock_ports_test.go -package=deploymenttimeline

// DeploymentReader reads the authoritative persisted lifecycle without mutation.
type DeploymentReader interface {
	// Get returns one deployment with its persisted execution attempts.
	Get(context.Context, string) (deploymentmodel.Deployment, error)
}

// GitReader resolves only the metadata needed by this projection.
type GitReader interface {
	// Commit reads metadata at the deployment's pinned revision.
	Commit(context.Context, string) (GitCommit, error)
}

// GitCommit omits file diffs and repository implementation details.
type GitCommit struct {
	// Author is the commit author's name.
	Author string
	// AuthorEmail is the commit author's email.
	AuthorEmail string
	// Message is the commit message.
	Message string
	// Time is the author timestamp.
	Time time.Time
}

// EventReader reuses Cluster's read contract with only the required operation.
type EventReader interface {
	// SearchEvents reads one filtered journal page; errors do not invalidate lifecycle evidence.
	SearchEvents(context.Context, clusterdomain.JournalQuery) (clusterdomain.JournalEventPage, error)
}
