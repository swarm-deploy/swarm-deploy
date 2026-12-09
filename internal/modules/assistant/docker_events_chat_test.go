package assistant

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	domain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain/journalmock"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestDockerEventInvestigationAndPostmortemThroughChat(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := conversation.NewSQLHistoryStorage(db)
	reader := journalmock.NewMockJournalReader(gomock.NewController(t))
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	journalEvent := domain.JournalEvent{ID: "event-1", OccurredAt: at, Action: "oom",
		StackName: "prod", ServiceName: "prod_api", Attributes: map[string]string{"exitCode": "137"}}
	reader.EXPECT().SearchEvents(gomock.Any(), domain.JournalQuery{From: at, StackNames: []string{"prod"},
		ServiceNames: []string{"prod_api"}, Limit: 20}).Return(domain.JournalEventPage{Events: []domain.JournalEvent{journalEvent}}, nil)
	reader.EXPECT().SearchEvents(gomock.Any(), domain.JournalQuery{From: at, StackNames: []string{"prod"},
		ServiceNames: []string{"prod_api"}, MinimumSeverity: domain.JournalSeverityError, Limit: 5}).
		Return(domain.JournalEventPage{Events: []domain.JournalEvent{journalEvent}}, nil)
	reader.EXPECT().GetEvent(gomock.Any(), "event-1").Return(journalEvent, nil)
	generator := postmortem.NewMockGenerator(gomock.NewController(t))
	generator.EXPECT().Generate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, evidence postmortem.Evidence) (postmortem.Generated, conversation.TokenUsage, error) {
		var names []string
		for _, message := range evidence.Messages {
			for _, call := range message.ToolCalls {
				names = append(names, call.Name)
				if call.Name == "docker_event_get" {
					assert.Contains(t, call.Result, `"exitCode":"137"`)
				}
			}
		}
		assert.Contains(t, names, "docker_event_list")
		assert.Contains(t, names, "docker_event_get")
		return postmortem.Generated{Title: "API OOM", Summary: "An OOM event was retained.", Markdown: "# API OOM",
			Resources: []model.Resource{{Stack: "prod", Service: "api"}}}, conversation.TokenUsage{}, nil
	})
	pm := postmortem.NewService(assistantrepository.NewPostmortemRepository(db), history, generator, db, "Postmortem created.")
	spec := config.Spec{}
	spec.Cluster.Journal.Endpoint = "node-journal:9000"
	executor := tools.NewExecutor(&resources.Module{}, nil, &gitops.Module{}, nil, nil, nil, &alertmanagement.Module{},
		&event.Module{}, &swarm.Swarm{}, nil, nil, nil, nil, nil, metrics.NewGroup(metrics.CreateGroupParams{}).MCP, spec, reader, nil)
	executor.RegisterPostmortemTools(pm)
	completer := llm.NewMockCompleter(gomock.NewController(t))
	var requests []llm.CompletionRequest
	toolCall := func(id, name, args string) llm.CompletionResponse {
		return llm.CompletionResponse{ToolCalls: []llm.ToolCall{{ID: id, Name: name, Arguments: args}}}
	}
	containsTool := func(req llm.CompletionRequest, name string) bool {
		return slices.ContainsFunc(req.Tools, func(tool llm.Tool) bool { return tool.Name == name })
	}
	resultFor := func(req llm.CompletionRequest, id string) string {
		for _, message := range req.Messages {
			if message.ToolCallID == id {
				return message.Content
			}
		}
		return ""
	}
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Times(5).DoAndReturn(func(_ context.Context, req llm.CompletionRequest) (llm.CompletionResponse, error) {
		requests = append(requests, req)
		switch len(requests) {
		case 1:
			return llm.CompletionResponse{Content: `{"route":"diagnostics","capabilities":["incident_history"],"operation":null,"scoped_request":""}`}, nil
		case 2:
			assert.False(t, containsTool(req, "docker_event_list"))
			return toolCall("cap", assistantCapabilityRequestTool, `{"capabilities":["docker_events"]}`), nil
		case 3:
			assert.True(t, containsTool(req, "docker_event_list"))
			assert.True(t, containsTool(req, "docker_event_get"))
			return toolCall("list", "docker_event_list", `{"from":"2026-12-05T10:00:00Z","stack_names":["prod"],"service_names":["prod_api"]}`), nil
		case 4:
			assert.Contains(t, resultFor(req, "list"), "event-1")
			assert.Contains(t, resultFor(req, "list"), `"service_name":"prod_api"`)
			return toolCall("get", "docker_event_get", `{"id":"event-1"}`), nil
		case 5:
			assert.Contains(t, resultFor(req, "get"), `"exitCode":"137"`)
			return toolCall("pm", "postmortem_generate", `{}`), nil
		default:
			t.Error("unexpected model completion")
			return llm.CompletionResponse{}, nil
		}
	})
	service, err := NewService(t.Context(), Config{
		Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, Enabled: true, ModelName: "test-model",
		MaxTokens: 200, ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
	}, serviceStore(t, nil), newRAGRepository(t), completer, llm.NewMockEmbedder(gomock.NewController(t)), executor,
		&dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	require.NoError(t, err)
	response := service.Chat(t.Context(), ChatRequest{Message: "Investigate OOM for prod/api and produce a postmortem"})
	require.Equal(t, StatusCompleted, response.Status, response.ErrorMessage)
	require.Len(t, response.Artifacts, 1)
	assert.Equal(t, conversation.ArtifactTypePostmortem, response.Artifacts[0].Type)
	chat, found, err := service.GetChat(t.Context(), response.ConversationID)
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, chat.IncidentInvestigation)
}
