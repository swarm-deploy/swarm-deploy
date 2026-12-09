package assistant

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"go.uber.org/mock/gomock"
)

func TestAssistantStructuredAnswerPreservesDetailsWithoutExtraCompletion(t *testing.T) {
	const summary = "The deployment failed during initialization."
	const details = "MIGRATION_SCHEMA_VERSION_MISMATCH; exit 42.\n\n```json\n{\"labels\":{\"example\":\"value\"}}\n```"
	const result = `{"status":"failed","error_code":"MIGRATION_SCHEMA_VERSION_MISMATCH","exit_code":42}`
	tools := NewMockToolExecutor(gomock.NewController(t))
	tools.EXPECT().Definitions().Return(assistantTestToolDefinitions()).AnyTimes()
	tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "deployment_get", ToolCallID: "load-deployment_get", Payload: `{"id":"deploy-42"}`}).Return(result, nil)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		captured := decodeCapturedChatRequest(t, req)
		assert.Contains(t, capturedToolNames(captured), "final_answer")
		assert.Equal(t, "required", captured.ToolChoice)
		assert.Empty(t, captured.ResponseFormat, "tool calling must remain available throughout investigation")
		requests++
		switch requests {
		case 1:
			writeChatResponse(t, w, "", testToolCalls(toolLoadName, `{"names":["deployment_get"]}`))
		case 2:
			writeChatResponse(t, w, "", testToolCalls("deployment_get", `{"id":"deploy-42"}`))
		case 3:
			assert.True(t, requestContains(captured, result))
			arguments, err := json.Marshal(map[string]string{"summary": summary, "details": details})
			require.NoError(t, err)
			writeChatResponse(t, w, "", testToolCalls("final_answer", string(arguments)))
		default:
			t.Error("unexpected extra model completion")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	history := newSQLHistory(t)
	svc := newAssistantTestServiceWithHistory(t, server.URL, serviceStore(t, nil), tools, nil, history)
	response := svc.Chat(t.Context(), ChatRequest{Message: "Explain deployment deploy-42, including the diagnostic details."})
	require.Equal(t, StatusCompleted, response.Status, response.ErrorMessage)
	assert.Equal(t, summary+"\n\n"+details, response.Answer)
	assert.Equal(t, 3, requests, "loader, read, and final answer; no summarizer call")
	chat, found, err := svc.GetChat(t.Context(), response.ConversationID)
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, chat.Messages, 2)
	assert.Equal(t, response.Answer, chat.Messages[1].Content)
	stored, found, err := history.ReadChat(t.Context(), response.ConversationID)
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, stored.Turns, 2)
	require.Len(t, stored.Turns[1].ToolCalls, 2, "presentation is not an operational tool result")
	assert.Equal(t, "deployment_get", stored.Turns[1].ToolCalls[1].Name)
}

func TestStructuredAnswerAfterToolLimitNeedsNoOperationalCall(t *testing.T) {
	completer := llm.NewMockCompleter(gomock.NewController(t))
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req llm.CompletionRequest) (llm.CompletionResponse, error) {
		require.Len(t, req.Tools, 1)
		assert.Equal(t, finalAnswerName, req.Tools[0].Name)
		return llm.CompletionResponse{ToolCalls: []llm.ToolCall{{Name: finalAnswerName, Arguments: `{"summary":"The evidence is incomplete.","details":"History was not retrieved."}`}}}, nil
	})
	g := &graph{chat: completer, config: Config{Localizer: testAssistantTexts(t, "en")}}
	state := &graphExecutionState{toolIterations: maxToolIterations}
	_, err := g.generateAnswerNode(state)(t.Context(), nil)
	require.NoError(t, err)
	assert.Equal(t, "The evidence is incomplete.\n\nHistory was not retrieved.", state.answer)
	assert.Empty(t, state.pendingToolCalls)
	assert.Empty(t, state.toolCalls)
	assert.Equal(t, maxToolIterations, state.toolIterations)
}

func TestAssistantRejectsInvalidStructuredAnswerWithoutExecutionOrRetry(t *testing.T) {
	for _, tc := range []struct {
		name      string
		arguments string
		mixed     bool
	}{
		{name: "malformed", arguments: `{"summary":`},
		{name: "missing summary", arguments: `{"details":"x"}`},
		{name: "empty summary", arguments: `{"summary":"  ","details":"x"}`},
		{name: "missing details", arguments: `{"summary":"x"}`},
		{name: "null details", arguments: `{"summary":"x","details":null}`},
		{name: "unknown member", arguments: `{"summary":"x","details":"","extra":"x"}`},
		{name: "duplicate member", arguments: `{"summary":"x","summary":"y","details":""}`},
		{name: "mixed mutation", arguments: `{"summary":"done","details":""}`, mixed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests++
				calls := testToolCalls("final_answer", tc.arguments)
				if tc.mixed {
					calls = append(testToolCalls("service_replicas_set", `{"service":"prod/api","replicas":2}`), calls...)
				}
				writeChatResponse(t, w, "", calls)
			}))
			defer server.Close()
			tools := NewMockToolExecutor(gomock.NewController(t))
			tools.EXPECT().Definitions().Return(assistantTestToolDefinitions()).AnyTimes()
			svc := newAssistantTestService(t, server.URL, serviceStore(t, nil), tools, nil)
			response := svc.Chat(t.Context(), ChatRequest{Message: "Explain the current status."})
			assert.Equal(t, StatusFailed, response.Status)
			assert.Empty(t, response.Answer)
			assert.Equal(t, 1, requests, "malformed answers do not trigger hidden retries")
		})
	}
}
