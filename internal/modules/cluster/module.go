package cluster

import (
	"fmt"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/infrastructure/collector"
	journalclient "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/infrastructure/journal"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// Module owns persisted cluster observations and their collectors.
type Module struct {
	// NodeStore provides access to the persisted node snapshot.
	NodeStore domain.NodeRepository
	// NodeCollector maintains the node snapshot from live Swarm observations.
	NodeCollector *collector.NodeCollector
	// Journal provides the optional Node Journal read API. It is nil when disabled.
	Journal domain.JournalReader
	// ResourceProfiles provides the optional metrics read API over the same journal connection.
	ResourceProfiles domain.ResourceProfileReader
	// Storage provides optional storage observations over the same journal connection.
	Storage       domain.StorageReader
	journalClient *journalclient.Client
}

// Container supplies dependencies required by the cluster module.
type Container interface {
	// GetStorage returns the shared database.
	GetStorage() storage.Database
	// GetSwarm returns the shared Swarm managers and event stream.
	GetSwarm() *swarm.Swarm
	// GetEventModule returns the event publication infrastructure.
	GetEventModule() *event.Module
}

// InitModule initializes the cluster module.
func InitModule(spec config.ClusterSpec, cnt Container) (*Module, error) {
	db := cnt.GetStorage()
	swm := cnt.GetSwarm()
	store := repository.NewNodeRepository(db)
	module := &Module{
		NodeStore: store,
		NodeCollector: collector.NewNodeCollector(
			swm.Nodes, store, cnt.GetEventModule().Dispatcher, db, swm.Events.SubscribeNodes(),
		),
	}
	if spec.Journal.Endpoint == "" {
		return module, nil
	}
	client, err := journalclient.NewClient(spec.Journal.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("initialize node journal: %w", err)
	}
	module.Journal = client
	module.ResourceProfiles = client
	module.Storage = client
	module.journalClient = client
	return module, nil
}

// Close releases optional cluster integrations.
func (m *Module) Close() error {
	if m == nil || m.journalClient == nil {
		return nil
	}
	return m.journalClient.Close()
}
