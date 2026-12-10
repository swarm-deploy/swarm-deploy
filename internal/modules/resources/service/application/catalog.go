// Package application coordinates catalog changes and their transactional Outbox publication.
package application

import (
	"context"
	"errors"
	"fmt"

	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

// Catalog applies complete discovery and deployment results with atomic change notifications.
type Catalog struct {
	store       modelstore.Store
	deployments *deploymentstore.Store
	db          storage.Database
	publisher   dispatcher.Dispatcher
}

// NewCatalog creates the Resources service catalog application.
func NewCatalog(store modelstore.Store, deployments *deploymentstore.Store, db storage.Database,
	publisher dispatcher.Dispatcher,
) *Catalog {
	return &Catalog{store: store, deployments: deployments, db: db, publisher: publisher}
}

// ReplaceUnmanagedSnapshot commits a complete discovery result and a full refresh only if changed.
func (c *Catalog) ReplaceUnmanagedSnapshot(ctx context.Context, services []model.Info) error {
	return c.db.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		changed, err := c.store.ReplaceUnmanagedSnapshot(ctx, services)
		if err != nil {
			return err
		}
		if !changed {
			return ctx.Err()
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		return c.publisher.Publish(ctx, &events.ServiceCatalogUpdated{})
	})
}

// ApplyDeployment preserves baseline and source receipt guards while applying the managed stack.
// New receipts commit without publication when the catalog has not changed.
func (c *Catalog) ApplyDeployment(ctx context.Context, sourceID string,
	deployment *events.DeploySuccess, services []model.Info,
) error {
	if sourceID == "" {
		return fmt.Errorf("service catalog projection requires source event ID")
	}
	return c.db.WithinTransaction(ctx, func(ctx context.Context) error {
		currentID, err := c.deployments.BaselineDeploymentID(ctx, deployment.StackName)
		if errors.Is(err, deploymentstore.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if currentID != deployment.DeploymentID {
			return nil
		}
		changed, err := c.store.ReplaceStackOnce(ctx, sourceID, deployment.StackName, services)
		if err != nil {
			return err
		}
		if !changed {
			return nil
		}
		return c.publisher.Publish(ctx, &events.ServiceCatalogUpdated{StackName: deployment.StackName})
	})
}
