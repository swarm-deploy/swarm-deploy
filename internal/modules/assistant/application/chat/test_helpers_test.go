package chat

import (
	"encoding/json/v2"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/messagecontext"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/operations"
	"go.opentelemetry.io/otel"

	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
)

func newTestConversationStorage() domain.ConversationStorage {
	return assistantrepository.NewInMemoryConversationStorage(time.Hour, MaxConversationTurns)
}

type capturedChatRequest struct {
	Messages []struct {
		Role       string `json:"role"`
		Content    string `json:"content"`
		Name       string `json:"name"`
		ToolCallID string `json:"tool_call_id"`
		ToolCalls  []struct {
			ID       string `json:"id"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	} `json:"messages"`
	Tools []struct {
		Function struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"function"`
	} `json:"tools"`
	Temperature     float64        `json:"temperature"`
	MaxTokens       int64          `json:"max_tokens"`
	ReasoningEffort string         `json:"reasoning_effort"`
	ResponseFormat  map[string]any `json:"response_format"`
}

func newRoutingTestService(
	t *testing.T,
	baseURL string,
	store *operations.MockServiceStore,
	tools routing.Executor,
	allowedTools []string,
) *Service {
	return newRoutingTestServiceWithLocale(t, baseURL, store, tools, allowedTools, nil, "en")
}

func newRoutingTestServiceWithHistory(
	t *testing.T,
	baseURL string,
	store *operations.MockServiceStore,
	tools routing.Executor,
	allowedTools []string,
	history domain.ConversationHistoryRepository,
) *Service {
	return newRoutingTestServiceWithLocale(t, baseURL, store, tools, allowedTools, history, "en")
}

func newRoutingTestServiceWithLocale(
	t *testing.T,
	baseURL string,
	store *operations.MockServiceStore,
	tools routing.Executor,
	allowedTools []string,
	history domain.ConversationHistoryRepository,
	locale string,
) *Service {
	t.Helper()
	return newTestChatService(
		Config{
			Localizer:               testAssistantTexts(t, locale),
			SystemTimezone:          time.UTC,
			Enabled:                 true,
			ModelName:               "test-model",
			Temperature:             0.3,
			MaxTokens:               64,
			AllowedTools:            allowedTools,
			ConversationInMemoryTTL: time.Hour,
			ConversationHistory:     history,
		},
		newTestConversationStorage(),
		store,
		newTestModelProvider(baseURL, "", ""),
		tools,
		&dispatcher.NopDispatcher{},
		metrics.NopAssistant{},
	)
}

func decodeCapturedChatRequest(t *testing.T, req *http.Request) capturedChatRequest {
	t.Helper()
	var captured capturedChatRequest
	require.NoError(t, json.UnmarshalRead(req.Body, &captured))
	return captured
}

func writeChatResponse(t *testing.T, w http.ResponseWriter, content string, toolCalls []map[string]any) {
	t.Helper()
	message := map[string]any{"content": content}
	if toolCalls != nil {
		message["tool_calls"] = toolCalls
	}
	require.NoError(t, json.MarshalWrite(w, map[string]any{
		"choices": []map[string]any{{"message": message, "finish_reason": "stop"}},
		"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 1, "total_tokens": 4},
	}))
}

func modelToolCall(id, name, arguments string) map[string]any {
	if arguments == "" {
		arguments = "{}"
	}
	return map[string]any{
		"id":   id,
		"type": "function",
		"function": map[string]any{
			"name":      name,
			"arguments": arguments,
		},
	}
}

func capturedToolNames(request capturedChatRequest) []string {
	names := make([]string, 0, len(request.Tools))
	for _, tool := range request.Tools {
		names = append(names, tool.Function.Name)
	}
	slices.Sort(names)
	return names
}

func requestContains(request capturedChatRequest, text string) bool {
	for _, message := range request.Messages {
		if strings.Contains(message.Content, text) {
			return true
		}
	}
	return false
}

func assistantTestToolDefinitions() []routing.ToolDefinition {
	names := []string{
		"target_resolve",
		"incident_context_get",
		"deploy_sync_trigger",
		"sync_pause_get",
		"sync_pause_set",
		"sync_pause_resume",
		"history_event_list",
		"alert_list",
		"alert_get",
		"deployment_list",
		"deployment_get",
		"deploy_timeline_get",
		"release_list",
		"release_get",
		"recommendation_list",
		"git_repository_diagnostics",
		"git_commit_list",
		"git_commit_diff",
		"swarm_node_list",
		"docker_network_list",
		"docker_plugin_list",
		"docker_secret_list",
		"service_list",
		"service_logs_get",
		"service_task_list",
		"service_health_get",
		"service_spec_get",
		"service_replicas_set",
		"service_restart_trigger",
		"service_webroute_ping",
		"dependency_graph_get",
		"registry_image_version_get",
		"external_repository_release_latest_get",
		"dns_name_resolve",
		"date",
		"self_metrics_list",
		"outbox_status_get",
		"assistant_prompt_injection_report",
	}
	writable := map[string]struct{}{
		string(config.AssistantToolNameDeploySyncTrigger): {}, string(config.AssistantToolNameSyncPauseSet): {}, string(config.AssistantToolNameSyncPauseResume): {},
		string(config.AssistantToolNameServiceReplicasSet): {}, string(config.AssistantToolNameServiceRestartTrigger): {},
	}
	core := map[string]struct{}{
		"target_resolve": {}, "incident_context_get": {}, "service_health_get": {},
		"service_spec_get": {}, "service_logs_get": {}, "service_task_list": {},
		"alert_list": {}, "deployment_list": {}, "deployment_get": {},
	}
	definitions := make([]routing.ToolDefinition, 0, len(names))
	for _, name := range names {
		_, isWritable := writable[name]
		tier := routing.ToolTierExtended
		if _, isCore := core[name]; isCore {
			tier = routing.ToolTierCore
		}
		definitions = append(definitions, routing.ToolDefinition{
			Name:        config.AssistantToolName(name),
			Tier:        tier,
			Description: name,
			ParametersJSONSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			Writable: isWritable,
			Terminal: isWritable || name == string(config.AssistantToolNameAssistantPromptInjectionReport),
		})
	}
	return definitions
}

func newTestChatService(
	cfg Config,
	storage domain.ConversationStorage,
	store operations.ServiceStore,
	completer domain.Completer,
	tools routing.Executor,
	events dispatcher.Dispatcher,
	observer metrics.Assistant,
) *Service {
	cfg.MessageContexts = messagecontext.NewMessageContextValidator(
		otel.Tracer("assistant-test"), messagecontext.LimitRule{},
		messagecontext.ReferencesRule{}, messagecontext.DuplicatesRule{},
	)
	return NewService(cfg, storage, store, completer, tools, events, observer)
}
