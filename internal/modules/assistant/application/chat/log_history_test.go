package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"go.uber.org/mock/gomock"
)

func TestLogResultsReachModelInFullOnlyOnce(t *testing.T) {
	const serviceArgs = `{"stack_name":"prod","service_name":"api","mode":"raw"}`
	const taskArgs = `{"task_id":"task-1","mode":"raw","parse":true,"attributes":` +
		`{"deployment_id":"app-42","alert_id":"external-1","stack":"ext","service":"billing"}}`
	const tasks = `{"tasks":[{"id":"task-1"}]}`
	serviceLogs := `{"count":2,"logs":["2026-12-10T06:52:01Z ERROR connection refused","2026-12-10T06:52:02Z ` +
		strings.Repeat("service-noise ", 1000) + `"]}`
	taskLogs := `{"count":2,"entries":[{"level":"ERROR","raw_message":"migration failed",` +
		`"attributes":{"deployment_id":"from-log-only"}},{"level":"INFO","raw_message":"` +
		strings.Repeat("task-noise ", 300) + `"}]}`

	ctrl := gomock.NewController(t)
	executor := routing.NewMockExecutor(ctrl)
	executor.EXPECT().Definitions().Return(append(toolChainDefinitions(), routing.ToolDefinition{
		Name: config.AssistantToolNameServiceTaskLogsGet, Category: "services",
		ParametersJSONSchema: map[string]any{"type": "object"},
	})).AnyTimes()
	executor.EXPECT().Execute(gomock.Any(), routing.Request{
		ToolName: "service_logs_get", ToolCallID: "logs", Payload: serviceArgs,
	}).Return(serviceLogs, nil)
	executor.EXPECT().Execute(gomock.Any(), routing.Request{
		ToolName: "service_task_list", ToolCallID: "tasks", Payload: "{}",
	}).Return(tasks, nil)
	executor.EXPECT().Execute(gomock.Any(), routing.Request{
		ToolName: "service_task_logs_get", ToolCallID: "task", Payload: taskArgs,
	}).Return(taskLogs, nil)

	responses := []domain.CompletionResponse{
		{ToolCalls: []domain.ModelToolCall{
			{ID: "logs", Name: "service_logs_get", Arguments: serviceArgs},
			{ID: "tasks", Name: "service_task_list", Arguments: "{}"},
		}},
		{ToolCalls: []domain.ModelToolCall{
			{ID: "load", Name: engine.ToolLoadToolName, Arguments: `{"names":["service_task_logs_get"]}`},
		}},
		{ToolCalls: []domain.ModelToolCall{{ID: "task", Name: "service_task_logs_get", Arguments: taskArgs}}},
		// A repeated batch forces one final request without tools.
		{ToolCalls: []domain.ModelToolCall{{ID: "repeat", Name: "service_task_logs_get", Arguments: taskArgs}}},
		{Content: "Investigation complete."},
		{Content: "The migration failed."},
	}
	var requests []domain.CompletionRequest
	completer := domain.NewMockCompleter(ctrl)
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Times(len(responses)).
		DoAndReturn(func(_ context.Context, req domain.CompletionRequest) (domain.CompletionResponse, error) {
			response := responses[len(requests)]
			requests = append(requests, req)
			return response, nil
		})

	history := newSQLHistory(t)
	service := newTestChatService(Config{
		Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, Enabled: true, ModelName: "test-model",
		MaxTokens: 64, ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
	}, newTestConversationStorage(), serviceStore(t, nil), completer, executor,
		&dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	first := service.Chat(t.Context(), domain.ChatRequest{Message: "Investigate prod/api"})
	require.Equal(t, domain.StatusCompleted, first.Status, first.ErrorMessage)
	require.Len(t, requests, 5)
	assert.Equal(t, serviceLogs, toolResultContent(t, requests[1], "logs"))
	for _, req := range requests[2:] {
		assertCompactedLog(t, req, "logs", "connection refused", "service-noise")
		assert.Equal(t, tasks, toolResultContent(t, req, "tasks"))
	}
	assert.Equal(t, taskLogs, toolResultContent(t, requests[3], "task"))
	assert.Empty(t, requests[4].Tools)
	assertCompactedLog(t, requests[4], "task", "migration failed", "task-noise")

	stored, found, err := history.ReadChat(t.Context(), first.ConversationID)
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, stored.Turns, 2)
	calls := stored.Turns[1].ToolCalls
	require.Len(t, calls, 4)
	assert.Equal(t, serviceLogs, calls[0].Result)
	assert.Equal(t, taskLogs, calls[3].Result)

	second := service.Chat(t.Context(), domain.ChatRequest{ConversationID: first.ConversationID, Message: "What did you find?"})
	require.Equal(t, domain.StatusCompleted, second.Status, second.ErrorMessage)
	require.Len(t, requests, 6)
	require.NotEmpty(t, requests[5].Messages)
	assert.Contains(t, requests[5].Messages[0].Content, "prod/api")
	assert.NotContains(t, requests[5].Messages[0].Content, "app-42")
	assert.NotContains(t, requests[5].Messages[0].Content, "external-1")
	assert.NotContains(t, requests[5].Messages[0].Content, "ext/billing")
	for _, msg := range requests[5].Messages {
		assert.NotEqual(t, "tool", msg.Role)
		assert.NotContains(t, msg.Content, "from-log-only")
		assert.NotContains(t, msg.Content, "service-noise")
		assert.NotContains(t, msg.Content, "task-noise")
	}
}

func assertCompactedLog(t *testing.T, req domain.CompletionRequest, id, example, noise string) {
	t.Helper()
	compact := toolResultContent(t, req, id)
	assert.LessOrEqual(t, len(compact), 512)
	assert.Contains(t, compact, example)
	for _, msg := range req.Messages {
		assert.NotContains(t, msg.Content, noise)
	}
}

func toolResultContent(t *testing.T, req domain.CompletionRequest, id string) string {
	t.Helper()
	for _, msg := range req.Messages {
		if msg.Role == "tool" && msg.ToolCallID == id {
			return msg.Content
		}
	}
	t.Fatalf("missing tool result for %q", id)
	return ""
}
