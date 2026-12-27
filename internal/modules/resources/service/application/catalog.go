// Package application collects service metadata and coordinates transactional catalog changes.
package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application/metadata/enrichment"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// Catalog collects, enriches and applies service metadata with atomic change notifications.
type Catalog struct {
	store       servicestore.Store
	deployments *deploymentstore.Store
	db          storage.Database
	publisher   dispatcher.Dispatcher
	swarm       *swarm.Swarm
	extractor   *enrichment.Extractor
	routes      *enrichment.WebRouteResolver
}

// NewCatalog creates the Resources service catalog application.
func NewCatalog(store servicestore.Store, deployments *deploymentstore.Store, db storage.Database,
	publisher dispatcher.Dispatcher, managers *swarm.Swarm, extractor *enrichment.Extractor,
) *Catalog {
	return &Catalog{
		store: store, deployments: deployments, db: db, publisher: publisher,
		swarm: managers, extractor: extractor, routes: enrichment.NewWebRouteResolver(),
	}
}

// ReplaceUnmanagedSnapshot discovers and enriches a complete Docker service snapshot
// before atomically applying external rows and publishing a full refresh only if changed.
func (c *Catalog) ReplaceUnmanagedSnapshot(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	listed, err := c.swarm.Services.ListServices(ctx, swarm.ListServicesFilter{})
	if err != nil {
		return err
	}
	snapshot := make([]domain.Info, 0, len(listed))
	for _, service := range listed {
		if err = ctx.Err(); err != nil {
			return err
		}
		if _, initJob := service.Labels[labelsdict.InitJobName]; initJob {
			continue
		}
		status := swarm.ServiceStatus{
			ID: service.ID, FullName: service.FullName, Stack: service.Stack, Service: service.Name,
			Spec: swarm.ProjectServiceSpec(service.ServiceSpec),
		}
		status.Spec.Image = service.Image
		status.Spec.Labels = service.Labels
		if container := service.ServiceSpec.TaskTemplate.ContainerSpec; container != nil {
			status.ContainerLabels = container.Labels
			status.ContainerEnv = container.Env
			status.ContainerConfigs = status.Spec.Configs
		}
		snapshot = append(snapshot, c.enrich(ctx, status,
			compose.Service{Name: service.Name, Image: service.Image}, nil))
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return c.replaceUnmanagedSnapshot(ctx, snapshot)
}

// ApplyDeployment collects metadata using the sanitized desired snapshot and live Docker state.
// Collection runs outside the write transaction; application retains baseline and receipt guards.
func (c *Catalog) ApplyDeployment(ctx context.Context, sourceID string, deployment *events.DeploySuccess) error {
	if sourceID == "" {
		return fmt.Errorf("service catalog projection requires source event ID")
	}
	if deployment.DeploymentID == "" {
		return fmt.Errorf("deployment reference missing")
	}
	desired, err := c.deployments.Desired(ctx, deployment.DeploymentID)
	if err != nil {
		return err
	}
	services := make([]domain.Info, 0, len(desired.Compose.Services))
	for _, service := range desired.Compose.Services {
		if err = ctx.Err(); err != nil {
			return err
		}
		status, statusErr := c.swarm.Services.GetStatus(ctx, swarm.NewServiceReference(deployment.StackName, service.Name))
		if statusErr != nil {
			slog.WarnContext(ctx, "[service-catalog] service status unavailable",
				slog.String("stack", deployment.StackName), slog.String("service", service.Name))
			status = swarm.ServiceStatus{Spec: swarm.ServiceSpec{Image: service.Image}}
		}
		status.Stack, status.Service = deployment.StackName, service.Name
		services = append(services, c.enrich(ctx, status, service, desired.Compose.Configs))
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return c.applyDeployment(ctx, sourceID, deployment, services)
}

// replaceUnmanagedSnapshot commits the complete discovery result.
func (c *Catalog) replaceUnmanagedSnapshot(ctx context.Context, services []domain.Info) error {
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

// applyDeployment preserves baseline and source receipt guards while applying collected enrichment.
func (c *Catalog) applyDeployment(ctx context.Context, sourceID string,
	deployment *events.DeploySuccess, services []domain.Info,
) error {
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

// ReleaseStack ignores delayed events after another deployment took ownership.
func (c *Catalog) ReleaseStack(ctx context.Context, envelope events.Envelope, d *events.StackDeletion) error {
	// A failed removal may have already deleted part of the stack. Collect
	// survivors before the transaction and retry delivery on Docker errors.
	var retained []string
	if d.Kind == events.TypeStackUnmanaged {
		live, err := c.swarm.Services.ListServices(ctx, swarm.ListServicesFilter{Stack: d.StackName})
		if err != nil {
			return err
		}
		for _, service := range live {
			if _, job := service.Labels[labelsdict.InitJobName]; !job {
				retained = append(retained, service.Name)
			}
		}
	}
	return c.db.WithinTransaction(ctx, func(ctx context.Context) error {
		ok, err := storage.AdvanceProjection(ctx, c.db, "catalog-release", d.StackName, envelope.OccurredAt, envelope.ID)
		if err != nil || !ok {
			return err
		}
		_, err = c.deployments.BaselineDeploymentID(ctx, d.StackName)
		if !errors.Is(err, deploymentstore.ErrNotFound) {
			return err
		}
		changed, err := c.store.ReleaseStack(ctx, d.StackName, retained)
		if err != nil || !changed {
			return err
		}
		return c.publisher.Publish(ctx, &events.ServiceCatalogUpdated{StackName: d.StackName})
	})
}
