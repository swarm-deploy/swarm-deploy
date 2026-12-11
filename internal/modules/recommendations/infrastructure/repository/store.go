package repository

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
)

type Store interface {
	// List returns recommendations matching filter.
	List(ctx context.Context, filter ListFilter) ([]domain.Recommendation, error)

	// UpdateStack replaces recommendations for stack.
	UpdateStack(ctx context.Context, stack string, recommendations []domain.Recommendation) error
}

type ListFilter struct {
	// Stack filters recommendations by stack name.
	Stack string
	// Limit limits the number of returned recommendations.
	Limit int
}
