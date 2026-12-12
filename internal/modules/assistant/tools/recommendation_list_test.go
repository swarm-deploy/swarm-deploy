package tools

import (
	"context"
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestRecommendationListExecute(t *testing.T) {
	ctx := context.Background()
	store := newRecommendationStore(t, ctx)
	require.NoError(t, store.UpdateStack(ctx, "api", []domain.Recommendation{
		{
			Severity:       domain.SeverityHigh,
			Type:           domain.TypeServiceResourcesUnspecified,
			Source:         domain.Source{File: "compose.api.yml", Digest: "sha256:api", Commit: "abc123"},
			Subject:        domain.Subject{Service: "web"},
			Title:          "Service resources are not specified",
			Recommendation: "Specify deploy.resources for the service.",
			CreatedAt:      time.Date(2026, time.March, 27, 10, 0, 0, 0, time.UTC),
		},
	}), "store api recommendations")
	require.NoError(t, store.UpdateStack(ctx, "worker", []domain.Recommendation{
		{
			Severity:       domain.SeverityMedium,
			Type:           domain.TypeServiceImageDigestUnspecified,
			Source:         domain.Source{File: "compose.worker.yml", Digest: "sha256:worker", Commit: "def456"},
			Subject:        domain.Subject{Service: "jobs"},
			Title:          "Image digest is not pinned",
			Recommendation: "Pin the service image with @sha256:...",
			CreatedAt:      time.Date(2026, time.March, 27, 11, 0, 0, 0, time.UTC),
		},
	}), "store worker recommendations")

	tool := NewRecommendationList(store)
	response, err := tool.Execute(ctx, routing.Request{
		Payload: recommendationListRequest{
			Stack: " api ",
			Limit: intPointer(1),
		},
	})
	require.NoError(t, err, "execute recommendation_list")

	var payload struct {
		Recommendations []domain.Recommendation `json:"recommendations"`
	}
	encoded, err := json.Marshal(response.Payload)
	require.NoError(t, err, "encode response payload")
	require.NoError(t, json.Unmarshal(encoded, &payload), "decode response payload")

	require.Len(t, payload.Recommendations, 1, "unexpected recommendations count")
	assert.Equal(t, "api", payload.Recommendations[0].Subject.Stack, "unexpected stack")
	assert.Equal(t, "web", payload.Recommendations[0].Subject.Service, "unexpected service")
	assert.Equal(t, "Specify deploy.resources for the service.", payload.Recommendations[0].Recommendation, "unexpected recommendation")
}

func TestRecommendationListExecuteFailsOnInvalidLimit(t *testing.T) {
	tool := NewRecommendationList(newRecommendationStore(t, context.Background()))

	_, err := tool.Execute(context.Background(), routing.Request{
		Payload: recommendationListRequest{
			Limit: intPointer(maxRecommendationsLimit + 1),
		},
	})
	require.Error(t, err, "expected limit error")
	assert.Contains(t, err.Error(), "limit must be <=", "unexpected error")
}

func newRecommendationStore(t *testing.T, _ context.Context) *repository.SQLStore {
	t.Helper()
	return repository.NewSQLStore(testutil.OpenSQLite(t))
}
