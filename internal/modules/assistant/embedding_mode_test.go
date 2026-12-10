package assistant

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/rag"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"go.uber.org/mock/gomock"
)

func TestServiceEmptyEmbeddingModelPreservesCacheAcrossRestart(t *testing.T) {
	for _, disabledName := range []string{"", "   "} {
		t.Run(disabledName, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			embedder := llm.NewMockEmbedder(ctrl)
			embedder.EXPECT().Embed(gomock.Any(), "embedding-model", gomock.Len(1)).
				Return([][]float64{{1, 0}}, llm.Usage{}, nil)
			store := serviceStore(t, []servicedomain.Info{{Stack: "app", Name: "api"}})
			repository := newRAGRepository(t)
			newService := func(embeddingName string) *Service {
				t.Helper()
				service, err := NewService(t.Context(), Config{
					Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC,
					ModelName: "chat-model", EmbeddingModelName: embeddingName, BaseURL: "https://provider.example/v1",
				}, store, repository, llm.NewMockCompleter(ctrl), embedder, NewMockToolExecutor(ctrl),
					&dispatcher.NopDispatcher{}, metrics.NopAssistant{})
				require.NoError(t, err)
				return service
			}
			enabled := newService("embedding-model")
			event := events.Envelope{Event: &events.ServiceCatalogUpdated{StackName: "app"}}
			require.NoError(t, enabled.RAGIndexSubscriber().Handle(t.Context(), event))
			previousCache, err := repository.ReadAll(t.Context())
			require.NoError(t, err)
			require.Len(t, previousCache, 1)
			previousMetadata, err := repository.ReadMetadata(t.Context())
			require.NoError(t, err)

			disabled := newService(disabledName)
			require.NoError(t, disabled.RAGIndexSubscriber().Handle(t.Context(), event))
			plan, usage, err := disabled.graph.retriever.Plan(t.Context(), "api")
			require.NoError(t, err)
			assert.Equal(t, rag.RetrievalPlanBranchLexical, plan.Branch())
			assert.Empty(t, usage)
			cache, err := repository.ReadAll(t.Context())
			require.NoError(t, err)
			assert.Equal(t, previousCache, cache)
			cacheMetadata, err := repository.ReadMetadata(t.Context())
			require.NoError(t, err)
			assert.Equal(t, previousMetadata, cacheMetadata)

			reenabled := newService("embedding-model")
			embedder.EXPECT().Embed(gomock.Any(), "embedding-model", []string{"api"}).
				Return([][]float64{{1, 0}}, llm.Usage{}, nil)
			plan, _, err = reenabled.graph.retriever.Plan(t.Context(), "api")
			require.NoError(t, err)
			assert.Equal(t, rag.RetrievalPlanBranchSemantic, plan.Branch(), "valid saved cache can be reused after re-enabling")
		})
	}
}
