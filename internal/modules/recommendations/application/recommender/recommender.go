package recommender

import (
	"context"
	"fmt"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/application/analyzer"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/infrastructure/repository"
)

type Recommender struct {
	analyzers analyzer.StackAnalyzer
	store     repository.Store
}

func NewRecommender(
	analyzers analyzer.StackAnalyzer,
	store repository.Store,
) *Recommender {
	return &Recommender{
		analyzers: analyzers,
		store:     store,
	}
}

func (r *Recommender) Recommend(ctx context.Context, stack domain.Stack) error {
	recs := r.analyzers.Analyze(ctx, stack)

	err := r.store.UpdateStack(ctx, stack.Name, recs)
	if err != nil {
		return fmt.Errorf("update stack recommendations: %w", err)
	}

	return nil
}

func (r *Recommender) Clear(ctx context.Context, stack string) error {
	return r.store.UpdateStack(ctx, stack, nil)
}
