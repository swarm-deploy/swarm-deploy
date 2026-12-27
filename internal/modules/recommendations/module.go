package recommendations

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/application/analyzer"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/application/recommender"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/application/subscriber"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

type Module struct {
	// Store persists and lists generated recommendations.
	Store repository.Store

	// Recommender analyzes stack state and updates stored recommendations.
	Recommender *recommender.Recommender

	// DeploySubscriber updates recommendations after deploy events.
	DeploySubscriber *subscriber.RecommenderEventSubscriber
}

type Container interface {
	// GetStorage returns the shared database.
	GetStorage() storage.Database
	GetEventModule() *event.Module
	// GetDeploymentsModule returns deployment persistence and execution infrastructure.
	GetDeploymentsModule() *deployments.Module
}

func InitModule(ctx context.Context, cfg *config.Config, cnt Container) (*Module, error) {
	store := repository.NewSQLStore(cnt.GetStorage())

	rec := recommender.NewRecommender(
		analyzer.Composite(
			analyzer.NewResourcesUnspecifiedAnalyzer(),
			analyzer.NewImageAnalyzer(),
			analyzer.NewRestartPolicyUnspecifiedAnalyzer(),
			analyzer.NewScheduledServiceSelfHealAnalyzer(cfg),
			analyzer.NewCronServiceAnalyzer(),
			analyzer.NewHostPortStartFirstAnalyzer(),
			analyzer.NewSwarmDeployDockerConfigAnalyzer(),
			analyzer.NewDockerSocketMountAnalyzer(),
			analyzer.NewServiceCapabilitiesAnalyzer(),
			analyzer.NewServiceSecretsAnalyzer(),
		),
		store,
	)

	m := &Module{
		Store:            store,
		Recommender:      rec,
		DeploySubscriber: subscriber.NewRecommenderEventSubscriber(cnt.GetDeploymentsModule().Store, rec),
	}

	projection := subscriber.NewOrderedSubscriber(cnt.GetStorage(), m.DeploySubscriber)
	if err := m.registerEventSubscribers(cnt.GetEventModule().Dispatcher, projection); err != nil {
		return nil, err
	}

	return m, nil
}

func (r *Module) registerEventSubscribers(
	eventDispatcher dispatcher.Dispatcher,
	subscriber dispatcher.Subscriber,
) error {
	return dispatcher.SubscribeMany(eventDispatcher,
		[]events.TypeName{events.TypeNameDeploySuccess, events.TypeNameDeployFailed,
			events.TypeNameStackDeleted, events.TypeNameStackUnmanaged}, "recommendations", subscriber)
}
