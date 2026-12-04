package cluster

import (
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/node"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// Module owns persisted cluster observations and their collectors.
type Module struct {
	// NodeStore provides access to the persisted node snapshot.
	NodeStore node.Repository
	// NodeCollector maintains the node snapshot from live Swarm observations.
	NodeCollector *node.Collector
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
func InitModule(cnt Container) *Module {
	db := cnt.GetStorage()
	swm := cnt.GetSwarm()
	store := node.NewSQLStore(db)
	return &Module{
		NodeStore: store,
		NodeCollector: node.NewNodeCollector(
			swm.Nodes, store, cnt.GetEventModule().Dispatcher, db, swm.Events.SubscribeNodes(),
		),
	}
}
