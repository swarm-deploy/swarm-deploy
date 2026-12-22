package chat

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
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/messagecontext"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

func TestPendingOperationFullRestartSkipsMainGenerationAndConfirmationSkipsModels(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.MarshalWrite(w, map[string]any{
			"choices": []map[string]any{{"message": map[string]any{
				"content": "",
				"tool_calls": []map[string]any{
					modelToolCall("op-1", engine.OperationPrepareToolName, `{"type":"service_restart_trigger","target":"core/api"}`),
				},
			}}},
			"usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 1, "total_tokens": 4},
		}))
	}))
	defer server.Close()

	tools := &fakeTools{
		definitions:   assistantTestToolDefinitions(),
		executeResult: `{"stack":"core","service":"api","replicas":2}`,
	}
	assistantService := newTestChatService(Config{
		Localizer:      testAssistantTexts(t, "en"),
		SystemTimezone: time.UTC,
		Enabled:        true, ModelName: "test-model", MaxTokens: 64,
		ConversationInMemoryTTL: time.Hour, ConversationHistory: newSQLHistory(t),
	}, newTestConversationStorage(), serviceStore(t, []servicedomain.Info{{Stack: "core", Name: "api"}}),
		newTestModelProvider(server.URL, "", ""), tools,
		&dispatcher.NopDispatcher{}, metrics.NopAssistant{})

	first := assistantService.Chat(context.Background(), domain.ChatRequest{Message: "Перезапусти core/api"})
	require.Equal(t, domain.StatusCompleted, first.Status)
	assert.Equal(t, "Restart `api` in stack `core`?", first.Answer)
	require.NotNil(t, first.Selection)
	assert.Equal(t, []domain.SelectionOption{
		{Label: "Yes", Value: "Yes"},
		{Label: "No", Value: "No"},
	}, first.Selection.Options)
	assert.Equal(t, 1, requests, "initial turn must call the model once to prepare the operation")
	assert.Empty(t, tools.calls)

	invalid := assistantService.Chat(context.Background(), domain.ChatRequest{
		ConversationID: first.ConversationID, Message: "да", RequestID: "invalid-context",
		Context: []domain.MessageContext{
			domain.NewMessageContext(domain.ServiceContextParams{Stack: "core", Service: "api"}),
			domain.NewMessageContext(domain.NodeContextParams{NodeID: "invalid"}),
		},
	})
	var rejection *messagecontext.ValidationError
	require.ErrorAs(t, invalid.RequestError, &rejection)
	assert.Nil(t, assistantService.runs.get("invalid-context"))
	_, stillPending := assistantService.operations.Pending(first.ConversationID)
	assert.True(t, stillPending)
	assert.Empty(t, tools.calls)

	second := assistantService.Chat(
		context.Background(), domain.ChatRequest{
			ConversationID: first.ConversationID, Message: "да",
			Context: []domain.MessageContext{domain.NewMessageContext(domain.ServiceContextParams{
				Stack: "other", Service: "web",
			})},
		},
	)
	require.Equal(t, domain.StatusCompleted, second.Status)
	assert.Contains(t, second.Answer, "Service restart completed successfully")
	assert.Equal(t, 1, requests, "confirmation must not call router or main model")
	assert.Equal(t, []string{string(config.AssistantToolNameServiceRestartTrigger)}, tools.calls)

	chats, listErr := assistantService.ListChats(context.Background())
	require.NoError(t, listErr)
	require.Len(t, chats, 1)
	require.NotNil(t, chats[0].Usage)
	assert.Equal(t, int64(4), chats[0].Usage.TotalTokens, "zero-usage confirmation must preserve prior usage")
}

func TestPendingOperationCollectsMissingReplicaCountBeforeConfirmation(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.MarshalWrite(w, map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": "",
					"tool_calls": []map[string]any{
						modelToolCall("op-1", engine.OperationPrepareToolName, `{"type":"service_replicas_set","target":"prod/api"}`),
					},
				},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 1, "total_tokens": 4},
		}))
	}))
	defer server.Close()

	tools := &fakeTools{
		definitions:   assistantTestToolDefinitions(),
		executeResult: `{"stack":"prod","service":"api","replicas":4}`,
	}
	assistantService := newTestChatService(Config{
		Localizer:      testAssistantTexts(t, "ru"),
		SystemTimezone: time.UTC,
		Enabled:        true, ModelName: "test-model", MaxTokens: 64,
		ConversationInMemoryTTL: time.Hour, ConversationHistory: newSQLHistory(t),
	}, newTestConversationStorage(), serviceStore(t, []servicedomain.Info{{Stack: "prod", Name: "api"}}),
		newTestModelProvider(server.URL, "", ""), tools,
		&dispatcher.NopDispatcher{}, metrics.NopAssistant{})

	first := assistantService.Chat(t.Context(), domain.ChatRequest{Message: "Измени количество реплик у prod/api"})
	require.Equal(t, domain.StatusCompleted, first.Status)
	assert.Equal(t, "Сколько реплик установить для `api` в стеке `prod`?", first.Answer)
	assert.Nil(t, first.Selection)
	assert.Equal(t, 1, requests, "initial turn must call the model once to prepare the operation")
	assert.Empty(t, tools.calls)

	second := assistantService.Chat(t.Context(), domain.ChatRequest{
		ConversationID: first.ConversationID,
		Message:        "4",
	})
	require.Equal(t, domain.StatusCompleted, second.Status)
	assert.Equal(t, "Установить 4 реплики для `api` в стеке `prod`?", second.Answer)
	require.NotNil(t, second.Selection)
	assert.Equal(t, []domain.SelectionOption{
		{Label: "Да", Value: "Да"},
		{Label: "Нет", Value: "Нет"},
	}, second.Selection.Options)
	assert.Equal(t, 1, requests, "replica collection must not call the model")
	assert.Empty(t, tools.calls)

	third := assistantService.Chat(t.Context(), domain.ChatRequest{
		ConversationID: first.ConversationID,
		Message:        "Да",
	})
	require.Equal(t, domain.StatusCompleted, third.Status)
	assert.Contains(t, third.Answer, "изменено на 4")
	assert.Equal(t, 1, requests, "confirmation must not call the model")
	assert.Equal(t, []string{string(config.AssistantToolNameServiceReplicasSet)}, tools.calls)
}

func TestPendingOperationReturnsAndPersistsAmbiguousServiceSelection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.MarshalWrite(w, map[string]any{
			"choices": []map[string]any{{"message": map[string]any{
				"content": "",
				"tool_calls": []map[string]any{
					modelToolCall("op-1", engine.OperationPrepareToolName, `{"type":"service_restart_trigger","target":"prometheus"}`),
				},
			}}},
		}))
	}))
	defer server.Close()

	history := newSQLHistory(t)
	assistantService := newTestChatService(Config{
		Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, Enabled: true, ModelName: "test-model",
		MaxTokens:               64,
		ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
	}, newTestConversationStorage(), serviceStore(t, []servicedomain.Info{
		{Stack: "infra-monitoring", Name: "infra-prometheus"},
		{Stack: "infra-monitoring", Name: "infra-prometheus-pushgateway"},
	}), newTestModelProvider(server.URL, "", ""),
		&fakeTools{definitions: assistantTestToolDefinitions()}, &dispatcher.NopDispatcher{}, metrics.NopAssistant{})

	response := assistantService.Chat(t.Context(), domain.ChatRequest{Message: "Restart prometheus"})
	require.Equal(t, domain.StatusCompleted, response.Status)
	require.NotNil(t, response.Selection)
	assert.Equal(t, []domain.SelectionOption{
		{Label: "infra-prometheus", Description: "infra-monitoring", Value: "infra-monitoring/infra-prometheus"},
		{Label: "infra-prometheus-pushgateway", Description: "infra-monitoring", Value: "infra-monitoring/infra-prometheus-pushgateway"},
	}, response.Selection.Options)

	chat, ok, readErr := assistantService.GetChat(t.Context(), response.ConversationID)
	require.NoError(t, readErr)
	require.True(t, ok)
	require.Len(t, chat.Messages, 2)
	require.NotNil(t, chat.Messages[1].Selection)
	assert.Equal(t, response.Selection.Options, chat.Messages[1].Selection.Options)
}
