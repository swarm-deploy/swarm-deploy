package assistant

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/rag"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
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

func TestTargetResolveSemanticLookupRecordsEmbeddingUsageInChat(t *testing.T) {
	cases := []struct {
		name            string
		embeddingModel  string
		setupEmbedder   func(*llm.MockEmbedder)
		wantInputTokens int64
		wantTotalTokens int64
	}{
		{
			name:           "semantic lookup adds embedding usage once",
			embeddingModel: "embedding-model",
			setupEmbedder: func(embedder *llm.MockEmbedder) {
				// Background index rebuild usage must remain separate from chat usage.
				embedder.EXPECT().Embed(gomock.Any(), "embedding-model", gomock.Len(1)).
					Return([][]float64{{1, 0}}, llm.Usage{InputTokens: 99, TotalTokens: 99}, nil)
				embedder.EXPECT().Embed(gomock.Any(), "embedding-model", []string{"payment gateway"}).
					Return([][]float64{{1, 0}}, llm.Usage{InputTokens: 7, TotalTokens: 7}, nil)
			},
			wantInputTokens: 10 + 5 + 7,
			wantTotalTokens: 12 + 8 + 7,
		},
		{
			name:           "lexical fallback after embedding error still records reported usage",
			embeddingModel: "embedding-model",
			setupEmbedder: func(embedder *llm.MockEmbedder) {
				embedder.EXPECT().Embed(gomock.Any(), "embedding-model", gomock.Len(1)).
					Return([][]float64{{1, 0}}, llm.Usage{InputTokens: 99, TotalTokens: 99}, nil)
				embedder.EXPECT().Embed(gomock.Any(), "embedding-model", []string{"payment gateway"}).
					Return(nil, llm.Usage{InputTokens: 7, TotalTokens: 7}, errors.New("upstream error"))
			},
			wantInputTokens: 10 + 5 + 7,
			wantTotalTokens: 12 + 8 + 7,
		},
		{
			name:            "disabled embeddings incur zero extra tokens",
			embeddingModel:  "",
			setupEmbedder:   func(*llm.MockEmbedder) {},
			wantInputTokens: 10 + 5,
			wantTotalTokens: 12 + 8,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			embedder := llm.NewMockEmbedder(ctrl)
			tc.setupEmbedder(embedder)

			completer := llm.NewMockCompleter(ctrl)
			gomock.InOrder(
				completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{
					ToolCalls: []llm.ToolCall{{
						ID:        "tr-1",
						Name:      "target_resolve",
						Arguments: `{"query":"payment gateway"}`,
					}},
					Usage: llm.Usage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12},
				}, nil),
				completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{
					Content: "Resolved billing/api.",
					Usage:   llm.Usage{InputTokens: 5, OutputTokens: 3, TotalTokens: 8},
				}, nil),
			)

			store := serviceStore(t, []servicedomain.Info{{Stack: "billing", Name: "api", FullName: "billing_api"}})
			history := conversation.NewSQLHistoryStorage(testutil.OpenSQLite(t))
			executor := tools.NewExecutor(
				&resources.Module{}, nil, &gitops.Module{}, nil, nil, nil, &alertmanagement.Module{},
				&event.Module{}, &swarm.Swarm{}, nil, nil, nil, nil, nil,
				metrics.NewGroup(metrics.CreateGroupParams{}).MCP, config.Spec{}, nil, nil, nil,
			)
			service, err := NewService(t.Context(), Config{
				Localizer:               testAssistantTexts(t, "en"),
				SystemTimezone:          time.UTC,
				Enabled:                 true,
				ModelName:               "chat-model",
				EmbeddingModelName:      tc.embeddingModel,
				BaseURL:                 "https://provider.example/v1",
				ConversationInMemoryTTL: time.Hour,
				ConversationHistory:     history,
			}, store, newRAGRepository(t), completer, embedder, executor,
				&dispatcher.NopDispatcher{}, metrics.NopAssistant{})
			require.NoError(t, err)
			executor.RegisterTargetResolveTool(store, nil, nil, nil, service.RAGSemanticFinder())

			if tc.embeddingModel != "" {
				require.NoError(t, service.RAGIndexSubscriber().Handle(t.Context(), events.Envelope{
					Event: &events.ServiceCatalogUpdated{StackName: "billing"},
				}))
			}

			resp := service.Chat(t.Context(), ChatRequest{Message: "Check payment gateway"})
			require.Equal(t, StatusCompleted, resp.Status)

			chat, found, err := service.GetChat(t.Context(), resp.ConversationID)
			require.NoError(t, err)
			require.True(t, found)
			require.NotNil(t, chat.Usage)
			assert.Equal(t, tc.wantInputTokens, chat.Usage.InputTokens)
			assert.Equal(t, tc.wantTotalTokens, chat.Usage.TotalTokens)
		})
	}
}
