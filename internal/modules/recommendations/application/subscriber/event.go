package subscriber

import (
	"context"
	"fmt"

	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/application/recommender"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
)

type RecommenderEventSubscriber struct {
	deployments *deploymentstore.Store
	recommender *recommender.Recommender
}

func NewRecommenderEventSubscriber(
	deployments *deploymentstore.Store,
	recommender *recommender.Recommender,
) *RecommenderEventSubscriber {
	return &RecommenderEventSubscriber{deployments: deployments, recommender: recommender}
}

func (r *RecommenderEventSubscriber) Name() string {
	return "Recommender"
}

func (r *RecommenderEventSubscriber) Handle(ctx context.Context, event events.Envelope) error {
	if d, ok := event.Event.(*events.StackDeletion); ok {
		return r.recommender.Clear(ctx, d.StackName)
	}
	stack, stackValid, err := r.stack(ctx, event)
	if err != nil {
		return err
	}
	if !stackValid {
		return nil
	}

	return r.recommender.Recommend(ctx, domain.Stack{
		Name:       stack.Name,
		Definition: stack.Definition,
		Commit:     stack.Commit,
	})
}

func (r *RecommenderEventSubscriber) stack(ctx context.Context, event events.Envelope) (domain.Stack, bool, error) {
	var meta events.DeployEvent

	switch e := event.Event.(type) {
	case *events.DeploySuccess:
		meta = e.DeployEvent
	case *events.DeployFailed:
		meta = e.DeployEvent
	default:
		return domain.Stack{}, false, nil
	}
	if meta.DeploymentID == "" {
		return domain.Stack{}, false, fmt.Errorf("deployment reference missing")
	}
	desired, err := r.deployments.Desired(ctx, meta.DeploymentID)
	if err != nil {
		return domain.Stack{}, false, err
	}

	return domain.Stack{
		Name:       meta.StackName,
		Definition: desired,
		Commit:     meta.Commit,
	}, true, nil
}
