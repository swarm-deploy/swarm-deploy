// Package deployments owns deployment persistence and execution infrastructure.
package deployments

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/pruner"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// Module contains deployment lifecycle and execution services exposed to consumers.
type Module struct {
	// Controller owns synchronous deployment execution, completion, and recovery.
	Controller *deploymentcontroller.Controller
	// Store persists and queries deployment lifecycle and sanitized desired state.
	Store *deploymentstore.Store
	// RunInitJobCleanup removes temporary services until the last deployment finishes and the queue drains.
	RunInitJobCleanup func(ctx context.Context, producersDone <-chan struct{})
}

// ModuleConfig contains deployment-owned runtime settings and explicit wiring inputs.
type ModuleConfig struct {
	// PollInterval controls polling for Init Jobs and service convergence.
	PollInterval time.Duration
	// InitJobMaxDuration limits one Init Job execution.
	InitJobMaxDuration time.Duration
	// AgeIdentity contains the mounted age identities used to decrypt deployment secrets.
	AgeIdentity []byte
	// GlobalPruneEnabled is the fallback prune policy when service and stack overrides are absent.
	GlobalPruneEnabled bool
}

// Container supplies dependencies required by the Deployments module.
type Container interface {
	// GetStorage returns the shared database and transactor.
	GetStorage() storage.Database
	// GetEventModule returns transactional event publication infrastructure.
	GetEventModule() *event.Module
	// GetMetrics returns the shared application metrics.
	GetMetrics() *metrics.Group
	// GetSwarm returns the shared Docker Swarm services.
	GetSwarm() *swarm.Swarm
}

// InitModule initializes deployment execution infrastructure.
func InitModule(_ context.Context, cfg ModuleConfig, cnt Container) (*Module, error) {
	stackDeployer := deployer.NewDeployer(
		cfg.PollInterval,
		cfg.InitJobMaxDuration,
		cnt.GetSwarm(),
		cnt.GetMetrics().Deploys,
		deployer.NewSecretResolver(
			deployer.NewAgeDecoder(cfg.AgeIdentity),
			deployer.PlaintextDecoder{},
		),
	)

	lifecycle := deploymentcontroller.NewService(cnt.GetStorage(), cnt.GetEventModule().Dispatcher)
	controller := deploymentcontroller.NewController(
		lifecycle,
		stackDeployer,
		cnt.GetSwarm().Services,
		pruner.NewServicePruner(
			cnt.GetSwarm().Services, cnt.GetEventModule().Dispatcher, cfg.GlobalPruneEnabled,
		),
		cnt.GetMetrics().Deploys,
	)
	return &Module{
		Controller: controller, Store: lifecycle.Store(),
		RunInitJobCleanup: stackDeployer.RunInitJobCleanup,
	}, nil
}
