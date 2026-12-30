package chat

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/messagecontext"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/operations"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"go.opentelemetry.io/otel"
	"go.uber.org/mock/gomock"
)

func newTestConversationStorage() domain.ConversationStorage {
	return assistantrepository.NewInMemoryConversationStorage(time.Hour, MaxConversationTurns)
}

func scriptedModel(t *testing.T, complete func(context.Context, domain.CompletionRequest) (domain.CompletionResponse, error)) *domain.MockCompleter {
	t.Helper()
	model := domain.NewMockCompleter(gomock.NewController(t))
	model.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(complete).MinTimes(1)
	return model
}

func chatResponse(content string, calls []domain.ModelToolCall) (domain.CompletionResponse, error) {
	return domain.CompletionResponse{Content: content, ToolCalls: calls, FinishReason: "stop", Usage: domain.TokenUsage{InputTokens: 3, OutputTokens: 1, TotalTokens: 4}}, nil
}

func newRoutingTestService(
	t *testing.T,
	model domain.Completer,
	store *operations.MockServiceStore,
	tools routing.Executor,
	allowedTools []string,
) *Service {
	return newRoutingTestServiceWithLocale(t, model, store, tools, allowedTools, nil, "en")
}

func newRoutingTestServiceWithHistory(
	t *testing.T,
	model domain.Completer,
	store *operations.MockServiceStore,
	tools routing.Executor,
	allowedTools []string,
	history domain.ConversationHistoryRepository,
) *Service {
	return newRoutingTestServiceWithLocale(t, model, store, tools, allowedTools, history, "en")
}

func newRoutingTestServiceWithLocale(
	t *testing.T,
	model domain.Completer,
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
		model,
		tools,
		&dispatcher.NopDispatcher{},
		metrics.NopAssistant{},
	)
}

func modelToolCall(id, name, arguments string) domain.ModelToolCall {
	if arguments == "" {
		arguments = "{}"
	}
	return domain.ModelToolCall{ID: id, Name: name, Arguments: arguments}
}

func capturedToolNames(request domain.CompletionRequest) []string {
	names := make([]string, 0, len(request.Tools))
	for _, tool := range request.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

func requestContains(request domain.CompletionRequest, text string) bool {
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
