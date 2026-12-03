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
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/node"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secretmanager"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/enrichment/metadata"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

type Module struct {
	// NetworkStore persists and queries observed network snapshots.
	NetworkStore network.Repository
	// NetworkCollector refreshes the observed network snapshot from Docker.
	NetworkCollector *network.Collector
	// NodeStore persists and queries observed node snapshots.
	NodeStore node.Repository
	// NodeCollector refreshes the observed node snapshot from Docker.
	NodeCollector *node.Collector
	// ServiceStore persists and queries service metadata snapshots.
	ServiceStore modelstore.Store
	// Secrets exposes persisted secret metadata and its collector.
	Secrets *secrets.Domain
	// SecretManagers discovers and controls Secret Manager services.
	SecretManagers *secretmanager.Domain

	cfg *config.Config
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

	nodeStore := node.NewSQLStore(cnt.GetStorage())
	networkStore := network.NewSQLStore(cnt.GetStorage())
	srv.NetworkStore = networkStore
	srv.NodeStore = nodeStore
	srv.ServiceStore = modelstore.NewSQLStore(cnt.GetStorage())

	srv.NodeCollector = node.NewNodeCollector(
		cnt.GetSwarm().Nodes,
		nodeStore,
		cnt.GetEventModule().Dispatcher,
		cnt.GetStorage(),
		cnt.GetSwarm().Events.SubscribeNodes(),
	)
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
	return cnt.GetEventModule().Dispatcher.Subscribe(events.TypeNameDeploySuccess, "service-metadata",
		dispatcher.External(service.NewSubscriber(
			s.ServiceStore, cnt.GetDeploymentsModule().Store, cnt.GetSwarm(), metadata.NewExtractor(),
			cnt.GetStorage(), cnt.GetEventModule().Dispatcher,
		)))
}
