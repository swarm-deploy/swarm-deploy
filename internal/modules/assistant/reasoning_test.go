package assistant

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"go.uber.org/mock/gomock"
)

func TestAssistantReasoningEffortPersistsAcrossToolLoop(t *testing.T) {
	for _, effort := range []string{"", "low", "none"} {
		t.Run("effort="+effort, func(t *testing.T) {
			requests := make(chan map[string]any, 3)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request map[string]any
				assert.NoError(t, json.UnmarshalRead(r.Body, &request))
				requests <- request
				switch len(requests) {
				case 1:
					writeChatResponse(t, w, `{"names":["date"]}`, nil)
				case 2:
					writeChatResponse(t, w, "", []map[string]any{modelFunctionToolCall("date-call", "date")})
				default:
					writeChatResponse(t, w, "The current date is December 11.", nil)
				}
			}))
			defer server.Close()
			tools := NewMockToolExecutor(gomock.NewController(t))
			tools.EXPECT().Definitions().Return([]routing.ToolDefinition{{
				Name: config.AssistantToolNameDate, ParametersJSONSchema: map[string]any{"type": "object"},
			}}).AnyTimes()
			tools.EXPECT().Execute(gomock.Any(), gomock.Any()).Return(`{"date":"2026-12-11"}`, nil)
			provider := newTestModelProvider(server.URL, "", "")
			service, err := NewService(t.Context(), Config{
				Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC,
				Enabled: true, ModelName: "test-model", BaseURL: server.URL,
				MaxTokens: 200, ReasoningEffort: effort, ConversationInMemoryTTL: time.Hour,
				ConversationHistory: newSQLHistory(t),
			}, serviceStore(t, nil), newRAGRepository(t), provider, provider, tools,
				&dispatcher.NopDispatcher{}, metrics.NopAssistant{})
			require.NoError(t, err)

			response := service.Chat(t.Context(), ChatRequest{Message: "What is the current date?"})
			require.Equal(t, StatusCompleted, response.Status)
			require.Len(t, requests, 3)
			for range 3 {
				request := <-requests
				if effort == "" {
					assert.NotContains(t, request, "reasoning_effort")
				} else {
					assert.Equal(t, effort, request["reasoning_effort"])
				}
			}
		})
	}
}

func TestServiceTargetResolverUsesReasoningEffort(t *testing.T) {
	completer := llm.NewMockCompleter(gomock.NewController(t))
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, request llm.CompletionRequest) (llm.CompletionResponse, error) {
			assert.Equal(t, "low", request.ReasoningEffort)
			return llm.CompletionResponse{Content: `{"status":"exact","candidate":"prod/api"}`}, nil
		},
	)
	services := []servicedomain.Info{{Stack: "prod", Name: "api"}}
	tools := NewMockToolExecutor(gomock.NewController(t))
	flow := newOperationFlow(Config{
		Localizer: testAssistantTexts(t, "en"), ModelName: "test-model", ReasoningEffort: "low",
	}, completer, serviceStore(t, services), tools, guard.NewInjectionChecker(), nil)
	resolution, _ := flow.serviceTargets.resolveFromServices(t.Context(), services, "public backend")
	assert.True(t, resolution.ok)
	assert.Equal(t, "prod", resolution.stack)
	assert.Equal(t, "api", resolution.service)
}
