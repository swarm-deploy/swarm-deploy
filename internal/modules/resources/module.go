package resources

import (
	"context"
	"fmt"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/network"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secretmanager"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application/metadata/enrichment"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application/subscriber"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

type Module struct {
	// NetworkStore persists and queries observed network snapshots.
	NetworkStore network.Repository
	// NetworkCollector refreshes the observed network snapshot from Docker.
	NetworkCollector *network.Collector
	// ServiceStore persists and queries service metadata snapshots.
	ServiceStore servicestore.Store
	// ServiceBootstrapper imports the initial Docker service snapshot once at startup.
	ServiceBootstrapper *service.Bootstrapper
	// Secrets exposes persisted secret metadata and its collector.
	Secrets *secrets.Domain
	// SecretManagers discovers and controls Secret Manager services.
	SecretManagers *secretmanager.Domain

	catalog *application.Catalog
	cfg     *config.Config
}

type Container interface {
	// GetStorage returns the shared database.
	GetStorage() storage.Database
	GetSwarm() *swarm.Swarm
	GetEventModule() *event.Module
	// GetDeploymentsModule returns deployment persistence and execution infrastructure.
	GetDeploymentsModule() *deployments.Module
}

func InitModule(
	ctx context.Context,
	cfg *config.Config,
	cnt Container,
) (*Module, error) {
	srv := &Module{
		cfg: cfg,
	}

	networkStore := network.NewSQLStore(cnt.GetStorage())
	srv.NetworkStore = networkStore
	srv.ServiceStore = servicestore.NewSQLStore(cnt.GetStorage())
	srv.catalog = application.NewCatalog(srv.ServiceStore, cnt.GetDeploymentsModule().Store,
		cnt.GetStorage(), cnt.GetEventModule().Dispatcher, cnt.GetSwarm(), enrichment.NewExtractor())
	srv.ServiceBootstrapper = service.NewBootstrapper(srv.catalog)

	srv.NetworkCollector = network.NewCollector(
		cnt.GetSwarm().Networks,
		networkStore,
		cnt.GetSwarm().Events.SubscribeNetworks(),
	)
	secretDomain, err := secrets.NewDomain(
		cnt.GetStorage(),
		cnt.GetSwarm().Secrets,
		cnt.GetSwarm().Events.SubscribeSecrets(),
	)
	if err != nil {
		return nil, fmt.Errorf("init secrets domain: %w", err)
	}
	srv.Secrets = secretDomain
	srv.SecretManagers = secretmanager.NewDomain(srv.ServiceStore)

	if err = srv.registerEventSubscribers(cnt); err != nil {
		return nil, err
	}

	return srv, nil
}

func (s *Module) registerEventSubscribers(cnt Container) error {
	return dispatcher.SubscribeMany(cnt.GetEventModule().Dispatcher,
		[]events.TypeName{events.TypeNameDeploySuccess, events.TypeNameStackDeleted, events.TypeNameStackUnmanaged},
		"service-metadata",
		dispatcher.External(subscriber.NewSubscriber(s.catalog)))
}
