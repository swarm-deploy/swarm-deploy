// Package releasemanagement projects service-scoped release descriptions from Deployment events.
package releasemanagement

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement/application/subscriber"
	releasemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

const subscriptionID = "release-management"

// Reader exposes read-only Release Management operations to internal consumers.
type Reader interface {
	// Get returns one release by internal ID.
	Get(ctx context.Context, id string) (releasemodel.Release, error)
	// List returns a stable cursor page matching the supplied filters.
	List(ctx context.Context, filter releasemodel.ListFilter) (releasemodel.Page, error)
	// ByDeployment returns releases linked to one Deployment.
	ByDeployment(ctx context.Context, deploymentID string) ([]releasemodel.Release, error)
	// DeploymentIDs returns newest links first when limit is positive, or the full oldest-first history otherwise.
	DeploymentIDs(ctx context.Context, releaseID string, limit int) ([]string, error)
}

// Module contains Release Management services exposed to internal consumers.
type Module struct {
	// Store is the read-only release model.
	Store Reader
	// Enabled reports whether projection and assistant capabilities are active.
	Enabled bool
}

//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=$GOFILE -destination=mocks_test.go -package=releasemanagement

// Container supplies dependencies required by Release Management.
type Container interface {
	// GetStorage returns the shared application database.
	GetStorage() storage.Database
	// GetEventModule returns durable event infrastructure.
	GetEventModule() *event.Module
	// GetDeploymentsModule returns the public Deployments reader.
	GetDeploymentsModule() *deployments.Module
}

// InitModule initializes the release read model and optional durable projection.
func InitModule(_ context.Context, cfg *config.Config, cnt Container) (*Module, error) {
	store := repository.NewSQLStore(cnt.GetStorage())
	module := &Module{Store: store, Enabled: cfg.Spec.ReleaseManagement.Enabled}
	if !module.Enabled {
		return module, nil
	}
	projection := subscriber.NewSubscriber(cnt.GetDeploymentsModule().Store, store)
	if err := dispatcher.SubscribeMany(
		cnt.GetEventModule().Dispatcher,
		[]events.TypeName{
			events.TypeNameDeploySuccess,
			events.TypeNameDeployFailed,
			events.TypeNameDeployInterrupted,
		},
		subscriptionID,
		projection,
	); err != nil {
		return nil, err
	}
	return module, nil
}
