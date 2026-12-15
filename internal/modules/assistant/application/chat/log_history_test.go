package chat

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"go.uber.org/mock/gomock"
)

func TestLogResultsReachModelInFullOnlyOnce(t *testing.T) {
	const serviceArgs = `{"stack_name":"prod","service_name":"api","mode":"raw"}`
	const taskArgs = `{"task_id":"task-1","mode":"raw","parse":true}`
	const tasks = `{"tasks":[{"id":"task-1"}]}`
	serviceLogs := `{"count":2,"logs":["2026-12-10T06:52:01Z ERROR connection refused","2026-12-10T06:52:02Z ` +
		strings.Repeat("service-noise ", 1000) + `"]}`
	taskLogs := `{"count":2,"entries":[{"level":"ERROR","raw_message":"migration failed",` +
		`"attributes":{"deployment_id":"from-log-only"}},{"level":"INFO","raw_message":"` +
		strings.Repeat("task-noise ", 300) + `"}]}`

	executor := routing.NewMockExecutor(gomock.NewController(t))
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

	var requests []capturedChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, decodeCapturedChatRequest(t, r))
		w.Header().Set("Content-Type", "application/json")
		switch len(requests) {
		case 1:
			writeChatResponse(t, w, "", []map[string]any{
				modelToolCall("logs", "service_logs_get", serviceArgs),
				modelToolCall("tasks", "service_task_list", "{}"),
			})
		case 2:
			writeChatResponse(t, w, "", []map[string]any{
				modelToolCall("load", engine.ToolLoadToolName, `{"names":["service_task_logs_get"]}`),
			})
		case 3:
			writeChatResponse(t, w, "", []map[string]any{modelToolCall("task", "service_task_logs_get", taskArgs)})
		case 4:
			// A repeated batch forces one final request without tools.
			writeChatResponse(t, w, "", []map[string]any{modelToolCall("repeat", "service_task_logs_get", taskArgs)})
		default:
			writeChatResponse(t, w, "Investigation complete.", nil)
		}
	}))
	defer server.Close()
	history := newSQLHistory(t)
	service := newRoutingTestServiceWithHistory(t, server.URL, serviceStore(t, nil), executor, nil, history)
	first := service.Chat(t.Context(), domain.ChatRequest{Message: "Investigate prod/api"})
	require.Equal(t, domain.StatusCompleted, first.Status)
	require.Len(t, requests, 5)
	assert.Equal(t, serviceLogs, toolResultContent(t, requests[1], "logs"))
	for _, req := range requests[2:] {
		compact := toolResultContent(t, req, "logs")
		assert.LessOrEqual(t, len(compact), 512)
		assert.Contains(t, compact, "connection refused")
		assert.False(t, requestContains(req, "service-noise"))
		assert.Equal(t, tasks, toolResultContent(t, req, "tasks"))
	}
	assert.Equal(t, taskLogs, toolResultContent(t, requests[3], "task"))
	assert.Empty(t, requests[4].Tools)
	assert.False(t, requestContains(requests[4], "task-noise"))
	assert.Contains(t, toolResultContent(t, requests[4], "task"), "migration failed")

	stored, found, err := history.ReadChat(t.Context(), first.ConversationID)
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, stored.Turns, 2)
	calls := stored.Turns[1].ToolCalls
	require.Len(t, calls, 4)
	assert.Equal(t, serviceLogs, calls[0].Result)
	assert.Equal(t, taskLogs, calls[3].Result)

	second := service.Chat(t.Context(), domain.ChatRequest{ConversationID: first.ConversationID, Message: "What did you find?"})
	require.Equal(t, domain.StatusCompleted, second.Status)
	require.Len(t, requests, 6)
	assert.Contains(t, requests[5].Messages[0].Content, "prod/api")
	assert.False(t, requestContains(requests[5], "from-log-only"))
	assert.False(t, requestContains(requests[5], "service-noise"))
	assert.False(t, requestContains(requests[5], "task-noise"))
}

func toolResultContent(t *testing.T, req capturedChatRequest, id string) string {
	t.Helper()
	for _, msg := range req.Messages {
		if msg.Role == "tool" && msg.ToolCallID == id {
			return msg.Content
		}
	}
	t.Fatalf("missing tool result for %q", id)
	return ""
}
