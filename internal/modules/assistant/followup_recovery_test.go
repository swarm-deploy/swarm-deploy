package assistant

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	builtin "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/enrichment/metadata"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	"go.uber.org/mock/gomock"
)

func TestAssistantDoesNotRevivePreparedQuestionAfterTopicChange(t *testing.T) {
	for _, stage := range []PendingOperationStage{PendingOperationCollecting, PendingOperationConfirmation} {
		t.Run(string(stage), func(t *testing.T) {
			const oldQuestion = "How many replicas should be set for api in prod?"
			tools := NewMockToolExecutor(gomock.NewController(t))
			tools.EXPECT().Definitions().Return(assistantTestToolDefinitions()).AnyTimes()
			tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "alert_list", ToolCallID: "load-alert_list", Payload: `{"status":"open"}`}).Return(`{"alerts":[]}`, nil)
			var requests []capturedChatRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				captured := decodeCapturedChatRequest(t, req)
				requests = append(requests, captured)
				assert.False(t, requestContains(captured, oldQuestion), "historical preparation must not advertise an active question")
				assert.True(t, requestContains(captured, "Current pending operation: none"))
				switch len(requests) {
				case 1:
					writeChatResponse(t, w, `{"names":["alert_list"]}`, nil)
				case 2:
					writeChatResponse(t, w, "", testToolCalls("alert_list", `{"status":"open"}`))
				case 3:
					writeChatResponse(t, w, "No open alerts. Would you like more details?", nil)
				case 4:
					writeChatResponse(t, w, `{"names":["operation_prepare"]}`, nil)
				case 5:
					writeChatResponse(t, w, "", testToolCalls("operation_prepare", `{"type":"service_replicas_set","target":"prod/api"}`))
				default:
					writeChatResponse(t, w, oldQuestion, nil)
				}
			}))
			defer server.Close()
			svc := newAssistantTestService(t, server.URL, serviceStore(t, []model.Info{{Stack: "prod", Name: "api"}}), tools, nil)
			svc.conversationStorage.Append("topic", false, conversation.Turn{Role: "user", Content: "Change replicas for prod/api"}, conversation.Turn{Role: "assistant", Content: oldQuestion, ToolCalls: []conversation.ToolCall{{Name: operationPrepareName, Arguments: `{"type":"service_replicas_set","target":"prod/api"}`, Result: oldQuestion}}})
			op := PendingOperation{Type: OperationServiceReplicasSet, Stage: stage, Target: "prod/api", Stack: "prod", Service: "api"}
			if stage == PendingOperationConfirmation {
				n := uint64(2)
				op.Replicas = &n
			}
			svc.graph.operations.pending.set("topic", op)
			response := svc.Chat(t.Context(), ChatRequest{ConversationID: "topic", Message: "Есть ли ошибки в кластере?"})
			require.Equal(t, StatusCompleted, response.Status, response.ErrorMessage)
			response = svc.Chat(t.Context(), ChatRequest{ConversationID: "topic", Message: "да"})
			require.Equal(t, StatusCompleted, response.Status, response.ErrorMessage)
			assert.Equal(t, "There is no operation awaiting confirmation. Please specify the action you want.", response.Answer)
			assert.Nil(t, response.Selection)
			_, pending := svc.graph.operations.pending.get("topic")
			assert.False(t, pending)
			assert.Equal(t, 5, len(requests), "rejected revival must not return to free generation")
			history, ok := svc.conversationStorage.Get("topic")
			require.True(t, ok)
			assert.Equal(t, oldQuestion, history.Turns[1].Content, "stored history is preserved")
		})
	}
}

func TestAssistantYesCanContinueReadOnlyInvestigation(t *testing.T) {
	tools := NewMockToolExecutor(gomock.NewController(t))
	tools.EXPECT().Definitions().Return(assistantTestToolDefinitions()).AnyTimes()
	tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "alert_list", ToolCallID: "load-alert_list", Payload: `{}`}).Return(`{"alerts":[]}`, nil)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		switch requests {
		case 1:
			writeChatResponse(t, w, `{"names":["alert_list"]}`, nil)
		case 2:
			writeChatResponse(t, w, "", testToolCalls("alert_list", `{}`))
		default:
			writeChatResponse(t, w, "No open alerts.", nil)
		}
	}))
	defer server.Close()
	svc := newAssistantTestService(t, server.URL, serviceStore(t, nil), tools, nil)
	svc.conversationStorage.Append("read", false, conversation.Turn{Role: "assistant", Content: "Shall I check open alerts?"})
	response := svc.Chat(t.Context(), ChatRequest{ConversationID: "read", Message: "yes"})
	require.Equal(t, StatusCompleted, response.Status, response.ErrorMessage)
	assert.Equal(t, "No open alerts.", response.Answer)
	assert.Equal(t, 3, requests)
}

func TestAssistantDiscoveryRejectsInferredCatalogFilterBeforeSelection(t *testing.T) {
	controller := gomock.NewController(t)
	tools := NewMockToolExecutor(controller)
	definitions := assistantTestToolDefinitions()
	for i := range definitions {
		if string(definitions[i].Name) == serviceListToolName {
			definitions[i] = builtin.NewServiceList(builtin.NewMockServicesReader(controller)).Definition()
		}
	}
	tools.EXPECT().Definitions().Return(definitions).AnyTimes()
	tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: serviceListToolName, ToolCallID: "load-service_list", Payload: `{}`}).Return(`{"services":[{"stack":"prod","name":"worker"},{"stack":"prod","name":"api"},{"stack":"stage","name":"api"}],"has_more":false}`, nil)
	tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "service_health_get", ToolCallID: "load-service_health_get", Payload: `{"stack_name":"prod","service_name":"worker"}`}).Return(`{"status":"healthy"}`, nil)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		captured := decodeCapturedChatRequest(t, req)
		requests++
		switch requests {
		case 1:
			writeChatResponse(t, w, `{"names":["service_health_get"]}`, nil)
		case 2:
			writeChatResponse(t, w, "", testToolCalls("service_health_get", `{"stack_name":"prod","service_name":"worker"}`))
		case 3:
			writeChatResponse(t, w, `{"names":["service_list"]}`, nil)
		case 4:
			for _, tool := range captured.Tools {
				if tool.Function.Name == serviceListToolName {
					properties, _ := tool.Function.Parameters["properties"].(map[string]any)
					assert.NotContains(t, properties, "stack")
					assert.Contains(t, properties, "offset")
					assert.Contains(t, properties, "limit")
					assert.Equal(t, false, tool.Function.Parameters["additionalProperties"])
				}
			}
			writeChatResponse(t, w, "", testToolCalls(serviceListToolName, `{"stack":"prod"}`))
		case 5:
			assert.True(t, requestContains(captured, "unfiltered"))
			writeChatResponse(t, w, "", testToolCalls(serviceListToolName, `{}`))
		case 6:
			writeChatResponse(t, w, "", testToolCalls("service_health_get", `{"stack_name":"prod","service_name":"worker"}`))
		default:
			writeChatResponse(t, w, "worker is healthy", nil)
		}
	}))
	defer server.Close()
	svc := newAssistantTestService(t, server.URL, serviceStore(t, []model.Info{{Stack: "prod", Name: "worker"}, {Stack: "prod", Name: "api", Metadata: metadata.Metadata{Description: "worker dependency"}}, {Stack: "stage", Name: "api", Metadata: metadata.Metadata{Description: "worker dependency"}}}), tools, nil)
	response := svc.Chat(t.Context(), ChatRequest{Message: "Проверь worker"})
	require.Equal(t, StatusCompleted, response.Status, response.ErrorMessage)
	assert.Nil(t, response.Selection)
	assert.Equal(t, "worker is healthy", response.Answer)
	assert.Equal(t, 7, requests)
	// The request-local restricted schema must not mutate the executor's schema.
	state := &graphExecutionState{effectiveToolSet: map[string]struct{}{serviceListToolName: {}}}
	request, _ := svc.graph.answerRequest(state)
	for _, tool := range request.Tools {
		if tool.Name == serviceListToolName {
			schema, ok := tool.ParametersJSONSchema.(map[string]any)
			require.True(t, ok)
			assert.Contains(t, schema["properties"], "stack")
		}
	}
}

func TestCatalogDiscoveryPreservesExplicitStackQueries(t *testing.T) {
	tools := NewMockToolExecutor(gomock.NewController(t))
	tools.EXPECT().Definitions().Return(assistantTestToolDefinitions()).AnyTimes()
	tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: serviceListToolName, Payload: `{"stack":"prod"}`}).Return(`{"services":[]}`, nil)
	g := &graph{tools: tools, config: Config{Localizer: testAssistantTexts(t, "en")}}
	state := &graphExecutionState{operationTurn: &operationTurn{}, userMessage: "Покажи сервисы стека prod", effectiveToolSet: map[string]struct{}{serviceListToolName: {}}, relevantServices: []model.Info{{Stack: "prod", Name: "api"}, {Stack: "stage", Name: "api"}}}
	_, _, err := g.executeGraphToolCall(t.Context(), state, llm.ToolCall{Name: serviceListToolName, Arguments: `{"stack":"prod"}`}, 1)
	require.NoError(t, err)
	assert.Nil(t, state.operationTurn.selection)
}
