package handlers

import (
	"context"
	"fmt"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/infrastructure/repository"
)

func (h *handler) ListRecommendations(
	ctx context.Context,
	params generated.ListRecommendationsParams,
) (*generated.RecommendationsResponse, error) {
	recommendations, err := h.recommendations.List(ctx, repository.ListFilter{
		Stack: params.Stack.Or(""),
		Limit: int(params.Limit.Or(0)),
	})
	if err != nil {
		return nil, fmt.Errorf("list recommendations: %w", err)
	}

	return &generated.RecommendationsResponse{
		Recommendations: toGeneratedRecommendations(recommendations),
	}, nil
}

func toGeneratedRecommendations(recommendations []domain.Recommendation) []generated.Recommendation {
	items := make([]generated.Recommendation, 0, len(recommendations))
	for _, recommendation := range recommendations {
		items = append(items, generated.Recommendation{
			Severity: string(recommendation.Severity),
			Type:     string(recommendation.Type),
			Source: generated.RecommendationSource{
				File:   recommendation.Source.File,
				Digest: recommendation.Source.Digest,
				Commit: recommendation.Source.Commit,
			},
			Subject: generated.RecommendationSubject{
				Stack:   recommendation.Subject.Stack,
				Service: recommendation.Subject.Service,
			},
			Title:          recommendation.Title,
			Recommendation: recommendation.Recommendation,
			CreatedAt:      recommendation.CreatedAt,
		})
	}

	return items
}
