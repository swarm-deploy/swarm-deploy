package assistant

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/chat"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/operations"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/rag"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/llmprovider"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func testRAGServiceStore(t *testing.T, services []servicedomain.Info) *operations.MockServiceStore {
	t.Helper()
	store := operations.NewMockServiceStore(gomock.NewController(t, gomock.WithOverridableExpectations()))
	store.EXPECT().ReadAll(gomock.Any()).Return(services, nil).AnyTimes()
	return store
}

func testRAGTexts(t *testing.T, locale string) *texts.Localizer {
	t.Helper()
	localizer, err := texts.New(locale)
	require.NoError(t, err)
	return localizer
}

func TestInitRAGEndpointIdentity(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		suffix string
		branch string
	}{
		{name: "same endpoint", branch: rag.RetrievalPlanBranchSemantic},
		{name: "trailing slash", suffix: "/", branch: rag.RetrievalPlanBranchSemantic},
		{name: "different endpoint", suffix: "/other", branch: rag.RetrievalPlanBranchLexical},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var providerCalls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.True(t, strings.HasSuffix(r.URL.Path, "/embeddings"))
				providerCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,0]}]}`))
			}))
			defer server.Close()

			repository := newRAGRepository(t)
			store := testRAGServiceStore(t, []servicedomain.Info{{Name: "api", Stack: "app", Image: "example/api:v1"}})
			newRAG := func(endpoint string) *ragComponents {
				t.Helper()
				bundle, err := initRAG(
					t.Context(), store, repository, llmprovider.NewOpenAI(endpoint, "test-token", "", ""), false,
					"embedding-model", endpoint, metrics.NopAssistant{},
				)
				require.NoError(t, err)
				return bundle
			}

			initial := newRAG(server.URL)
			assert.Zero(t, providerCalls.Load(), "empty cache must not trigger embedding calls")
			event := events.Envelope{Event: &events.ServiceCatalogUpdated{StackName: "app"}}
			require.NoError(t, initial.subscriber.Handle(t.Context(), event))
			require.Equal(t, int64(1), providerCalls.Load())
			previousCache, err := repository.ReadAll(t.Context())
			require.NoError(t, err)
			require.Len(t, previousCache, 1)
			require.NotEmpty(t, previousCache[0].EndpointHash)

			restored := newRAG(" " + server.URL + testCase.suffix + " ")
			assert.Equal(t, int64(1), providerCalls.Load(), "restore must not call the embedding provider")
			plan, _, err := restored.retriever.Plan(t.Context(), "api")
			require.NoError(t, err)
			assert.Equal(t, testCase.branch, plan.Branch())
			if testCase.branch == rag.RetrievalPlanBranchSemantic {
				assert.Equal(t, int64(2), providerCalls.Load(), "only the query is embedded after restore")
				return
			}

			assert.Equal(t, int64(1), providerCalls.Load(), "invalid cache must keep retrieval lexical")
			unchangedCache, err := repository.ReadAll(t.Context())
			require.NoError(t, err)
			assert.Equal(t, previousCache, unchangedCache, "invalidation must not rewrite persisted embeddings")
			require.NoError(t, restored.subscriber.Handle(t.Context(), event))
			assert.Equal(t, int64(2), providerCalls.Load(), "catalog update refreshes the invalid stack entry")
			newCache, err := repository.ReadAll(t.Context())
			require.NoError(t, err)
			require.Len(t, newCache, 1)
			assert.NotEqual(t, previousCache[0].EndpointHash, newCache[0].EndpointHash)
			plan, _, err = restored.retriever.Plan(t.Context(), "api")
			require.NoError(t, err)
			assert.Equal(t, rag.RetrievalPlanBranchSemantic, plan.Branch())
			assert.Equal(t, int64(3), providerCalls.Load())

			restarted := newRAG(server.URL + testCase.suffix)
			assert.Equal(t, int64(3), providerCalls.Load(), "rebuilt cache restores without embedding calls")
			plan, _, err = restarted.retriever.Plan(t.Context(), "api")
			require.NoError(t, err)
			assert.Equal(t, rag.RetrievalPlanBranchSemantic, plan.Branch())
			assert.Equal(t, int64(4), providerCalls.Load())
		})
	}
}

func TestServiceEmptyEmbeddingModelPreservesCacheAcrossRestart(t *testing.T) {
	for _, disabledName := range []string{"", "   "} {
		t.Run(disabledName, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			embedder := domain.NewMockEmbedder(ctrl)
			embedder.EXPECT().Embed(gomock.Any(), "embedding-model", gomock.Len(1)).
				Return([][]float64{{1, 0}}, domain.TokenUsage{}, nil)
			store := testRAGServiceStore(t, []servicedomain.Info{{Stack: "app", Name: "api"}})
			repository := newRAGRepository(t)
			newRAG := func(embeddingName string) *ragComponents {
				t.Helper()
				bundle, err := initRAG(
					t.Context(), store, repository, embedder, false,
					embeddingName, "https://provider.example/v1", metrics.NopAssistant{},
				)
				require.NoError(t, err)
				return bundle
			}
			enabled := newRAG("embedding-model")
			event := events.Envelope{Event: &events.ServiceCatalogUpdated{StackName: "app"}}
			require.NoError(t, enabled.subscriber.Handle(t.Context(), event))
			previousCache, err := repository.ReadAll(t.Context())
			require.NoError(t, err)
			require.Len(t, previousCache, 1)
			previousMetadata, err := repository.ReadMetadata(t.Context())
			require.NoError(t, err)

			disabled := newRAG(disabledName)
			require.NoError(t, disabled.subscriber.Handle(t.Context(), event))
			plan, usage, err := disabled.retriever.Plan(t.Context(), "api")
			require.NoError(t, err)
			assert.Equal(t, rag.RetrievalPlanBranchLexical, plan.Branch())
			assert.Empty(t, usage)
			cache, err := repository.ReadAll(t.Context())
			require.NoError(t, err)
			assert.Equal(t, previousCache, cache)
			cacheMetadata, err := repository.ReadMetadata(t.Context())
			require.NoError(t, err)
			assert.Equal(t, previousMetadata, cacheMetadata)

			reenabled := newRAG("embedding-model")
			embedder.EXPECT().Embed(gomock.Any(), "embedding-model", []string{"api"}).
				Return([][]float64{{1, 0}}, domain.TokenUsage{}, nil)
			plan, _, err = reenabled.retriever.Plan(t.Context(), "api")
			require.NoError(t, err)
			assert.Equal(t, rag.RetrievalPlanBranchSemantic, plan.Branch(), "valid saved cache can be reused after re-enabling")
		})
	}
}

func TestTargetResolveSemanticLookupRecordsEmbeddingUsageInChat(t *testing.T) {
	cases := []struct {
		name            string
		embeddingModel  string
		setupEmbedder   func(*domain.MockEmbedder)
		wantInputTokens int64
		wantTotalTokens int64
	}{
		{
			name:           "semantic lookup adds embedding usage once",
			embeddingModel: "embedding-model",
			setupEmbedder: func(embedder *domain.MockEmbedder) {
				// Background index rebuild usage must remain separate from chat usage.
				embedder.EXPECT().Embed(gomock.Any(), "embedding-model", gomock.Len(1)).
					Return([][]float64{{1, 0}}, domain.TokenUsage{InputTokens: 99, TotalTokens: 99}, nil)
				embedder.EXPECT().Embed(gomock.Any(), "embedding-model", []string{"payment gateway"}).
					Return([][]float64{{1, 0}}, domain.TokenUsage{InputTokens: 7, TotalTokens: 7}, nil)
			},
			wantInputTokens: 10 + 5 + 7,
			wantTotalTokens: 12 + 8 + 7,
		},
		{
			name:           "lexical fallback after embedding error still records reported usage",
			embeddingModel: "embedding-model",
			setupEmbedder: func(embedder *domain.MockEmbedder) {
				embedder.EXPECT().Embed(gomock.Any(), "embedding-model", gomock.Len(1)).
					Return([][]float64{{1, 0}}, domain.TokenUsage{InputTokens: 99, TotalTokens: 99}, nil)
				embedder.EXPECT().Embed(gomock.Any(), "embedding-model", []string{"payment gateway"}).
					Return(nil, domain.TokenUsage{InputTokens: 7, TotalTokens: 7}, errors.New("upstream error"))
			},
			wantInputTokens: 10 + 5 + 7,
			wantTotalTokens: 12 + 8 + 7,
		},
		{
			name:            "disabled embeddings incur zero extra tokens",
			embeddingModel:  "",
			setupEmbedder:   func(*domain.MockEmbedder) {},
			wantInputTokens: 10 + 5,
			wantTotalTokens: 12 + 8,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			embedder := domain.NewMockEmbedder(ctrl)
			tc.setupEmbedder(embedder)

			completer := domain.NewMockCompleter(ctrl)
			gomock.InOrder(
				completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(domain.CompletionResponse{
					ToolCalls: []domain.ModelToolCall{{
						ID:        "tr-1",
						Name:      "target_resolve",
						Arguments: `{"query":"payment gateway"}`,
					}},
					Usage: domain.TokenUsage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12},
				}, nil),
				completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(domain.CompletionResponse{
					Content: "Resolved billing/api.",
					Usage:   domain.TokenUsage{InputTokens: 5, OutputTokens: 3, TotalTokens: 8},
				}, nil),
			)

			store := testRAGServiceStore(t, []servicedomain.Info{{Stack: "billing", Name: "api", FullName: "billing_api"}})
			history := assistantrepository.NewConversationHistoryRepository(testutil.OpenSQLite(t))
			ragBundle, err := initRAG(
				t.Context(), store, newRAGRepository(t), embedder, false,
				tc.embeddingModel, "https://provider.example/v1", metrics.NopAssistant{},
			)
			require.NoError(t, err)
			executor := tools.NewExecutor(tools.Dependencies{
				Metrics:               metrics.NopMCP{},
				Services:              store,
				SemanticServiceFinder: ragBundle.finder,
			})
			service := chat.NewService(chat.Config{
				Localizer:               testRAGTexts(t, "en"),
				SystemTimezone:          time.UTC,
				Enabled:                 true,
				ModelName:               "chat-model",
				ConversationInMemoryTTL: time.Hour,
				ConversationHistory:     history,
			}, assistantrepository.NewInMemoryConversationStorage(time.Hour, chat.MaxConversationTurns),
				store, completer, executor,
				&dispatcher.NopDispatcher{}, metrics.NopAssistant{})

			if tc.embeddingModel != "" {
				require.NoError(t, ragBundle.subscriber.Handle(t.Context(), events.Envelope{
					Event: &events.ServiceCatalogUpdated{StackName: "billing"},
				}))
			}

			resp := service.Chat(t.Context(), domain.ChatRequest{Message: "Check payment gateway"})
			require.Equal(t, domain.StatusCompleted, resp.Status)

			chat, found, err := service.GetChat(t.Context(), resp.ConversationID)
			require.NoError(t, err)
			require.True(t, found)
			require.NotNil(t, chat.Usage)
			assert.Equal(t, tc.wantInputTokens, chat.Usage.InputTokens)
			assert.Equal(t, tc.wantTotalTokens, chat.Usage.TotalTokens)
		})
	}
}

func TestDedicatedRAGRepairsMissedStacksOnNextCatalogEvent(t *testing.T) {
	ctx := t.Context()
	embedder := domain.NewMockEmbedder(gomock.NewController(t))
	dir := t.TempDir()
	path := filepath.Join(dir, "assistant.sqlite")
	dbs, err := storage.OpenSQLiteDatabases(ctx, dir, "", path, true)
	require.NoError(t, err)
	require.NoError(t, dbs.AssistantError)
	repository := assistantrepository.NewEmbeddingRepository(dbs.Assistant)
	services := []servicedomain.Info{{Stack: "app", Name: "api"}, {Stack: "old", Name: "retired"}}
	store := testRAGServiceStore(t, services)
	start := func() *ragComponents {
		t.Helper()
		bundle, err := initRAG(ctx, store, repository, embedder, true, "model", "https://provider.example", metrics.NopAssistant{})
		require.NoError(t, err)
		return bundle
	}
	initial := start()
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(2)).
		Return([][]float64{{1, 0}, {0, 1}}, domain.TokenUsage{}, nil)
	require.NoError(t, initial.subscriber.Handle(ctx, events.Envelope{Event: &events.ServiceCatalogUpdated{}}))

	require.NoError(t, dbs.Close())
	// One stack disappeared and a new one was deployed while the database was offline.
	services[1] = servicedomain.Info{Stack: "jobs", Name: "worker"}
	dbs, err = storage.OpenSQLiteDatabases(ctx, dir, "", path, true)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dbs.Close()) })
	require.NoError(t, dbs.AssistantError)
	repository = assistantrepository.NewEmbeddingRepository(dbs.Assistant)
	recovered := start()
	plan, _, err := recovered.retriever.Plan(ctx, "worker")
	require.NoError(t, err)
	assert.Equal(t, rag.RetrievalPlanBranchLexical, plan.Branch())
	event := events.Envelope{Event: &events.ServiceCatalogUpdated{StackName: "app"}}
	// The first update affects an unrelated stack. Keep the repair pending after a failed attempt.
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(1)).
		Return(nil, domain.TokenUsage{}, assert.AnError)
	require.Error(t, recovered.subscriber.Handle(ctx, event))
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(1)).
		Return([][]float64{{1, 1}}, domain.TokenUsage{}, nil)
	require.NoError(t, recovered.subscriber.Handle(ctx, event))
	entries, err := repository.ReadAll(ctx)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "api", entries[0].Service)
	assert.Equal(t, []float64{1, 0}, entries[0].Vector)
	assert.Equal(t, "worker", entries[1].Service)
	assert.Equal(t, []float64{1, 1}, entries[1].Vector)
	// Subsequent events are incremental again.
	services[1].Image = "worker:v2"
	require.NoError(t, recovered.subscriber.Handle(ctx, event))
}
