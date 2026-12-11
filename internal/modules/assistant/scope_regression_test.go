package assistant

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"go.uber.org/mock/gomock"
)

func TestScopedReadArgumentsMatchServiceAndStack(t *testing.T) {
	for _, tc := range []struct {
		name, args string
		matches    bool
	}{
		{"separate fields", `{"stack_name":"prod","service_name":"worker"}`, false},
		{"deployment fields", `{"stack":"prod","service":"worker"}`, false},
		{"matching fields", `{"stack_name":"prod","service_name":"api"}`, true},
		{"qualified slash", `{"service":"prod/api"}`, true},
		{"qualified underscore", `{"service":"prod_api"}`, true},
		{"other full name", `{"stack":"prod","service":"prod/worker"}`, false},
		{"names filter", `{"stack_names":["prod"],"service_names":["prod_worker"]}`, false},
		{"matching names filter", `{"service_names":["prod_worker","prod_api"]}`, true},
		{"stack only", `{"stack":"prod"}`, true},
		{"stack names only", `{"stack_names":["prod"]}`, true},
		{"empty names means stack", `{"stack_names":["prod"],"service_names":[]}`, true},
		{"stack prefix", `{"stack":"prod-blue"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := &graphExecutionState{effectiveToolSet: map[string]struct{}{"reader": {}},
				relevantServices: []servicedomain.Info{{Stack: "prod", Name: "api"}, {Stack: "stage", Name: "api"}}}
			assert.Equal(t, tc.matches, len(ambiguousReadTargets(state, llm.ToolCall{Name: "reader", Arguments: tc.args})) > 0)
		})
	}
}

func TestGraphReadsWorkerDespiteUnrelatedDuplicateAPI(t *testing.T) {
	tools := NewMockToolExecutor(gomock.NewController(t))
	tools.EXPECT().Definitions().Return(assistantTestToolDefinitions()).AnyTimes()
	args := `{"stack_name":"prod","service_name":"worker"}`
	tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "service_health_get", Payload: args}).Return(`{"healthy":true}`, nil)
	g := &graph{tools: tools, config: Config{Localizer: testAssistantTexts(t, "en")}}
	state := &graphExecutionState{operationTurn: &operationTurn{}, userMessage: "Проверь worker",
		effectiveToolSet: map[string]struct{}{"service_health_get": {}},
		relevantServices: []servicedomain.Info{{Stack: "prod", Name: "worker"}, {Stack: "prod", Name: "api"}, {Stack: "stage", Name: "api"}},
		toolCalls: []conversation.ToolCall{{Name: deploymentListToolName, Arguments: `{"service":"worker"}`,
			Result: `{"deployments":[{"id":"worker-deploy","stack":"prod"}]}`}}}
	result, _, err := g.executeGraphToolCall(t.Context(), state, llm.ToolCall{Name: "service_health_get", Arguments: args}, 1)
	require.NoError(t, err)
	assert.JSONEq(t, `{"healthy":true}`, result)
	assert.Nil(t, state.operationTurn.selection)
	assert.Empty(t, state.terminalTool)
}

func TestReadScopeExplicitQualifiedNamesAndCatalogPages(t *testing.T) {
	state := &graphExecutionState{effectiveToolSet: map[string]struct{}{"service_spec_get": {}},
		toolCalls: []conversation.ToolCall{
			{Name: "service_list", Arguments: `{}`, Result: `{"services":[{"stack":"prod","name":"api"}],"has_more":true,"next_offset":1}`},
			{Name: "service_list", Arguments: `{"offset":1}`, Result: `{"services":[{"stack":"stage","name":"api"}],"has_more":false}`},
		}}
	call := llm.ToolCall{Name: "service_spec_get", Arguments: `{"stack_name":"prod","service_name":"api"}`}
	assert.ElementsMatch(t, []string{"prod/api", "stage/api"}, ambiguousReadTargets(state, call))
	for _, text := range []string{"Покажи prod/api", "Покажи prod_api"} {
		state.userMessage = text
		assert.Empty(t, ambiguousReadTargets(state, call))
	}
	state.userMessage = "Покажи api"
	state.history = []conversation.Turn{{Role: "assistant", ToolCalls: state.toolCalls}}
	state.toolCalls = nil
	assert.Len(t, ambiguousReadTargets(state, call), 2, "previous discovery must preserve duplicate identities")
}

func TestAssistantSpecDiscoveryRespectsAllowlist(t *testing.T) {
	for _, tc := range []struct {
		name, result    string
		discoveryError  error
		read, selection bool
	}{
		{name: "complete unique catalog", result: `{"services":[{"stack":"prod","name":"worker"}],"has_more":false}`, read: true},
		{name: "duplicate", result: `{"services":[{"stack":"prod","name":"worker"},{"stack":"stage","name":"worker"}],"has_more":false}`, selection: true},
		{name: "failed discovery", result: `{"services":[{"stack":"prod","name":"worker"}],"has_more":false}`, discoveryError: errors.New("unavailable")},
		{name: "incomplete catalog", result: `{"services":[{"stack":"prod","name":"worker"}],"has_more":true,"next_offset":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tools := NewMockToolExecutor(gomock.NewController(t))
			tools.EXPECT().Definitions().Return(assistantTestToolDefinitions()).AnyTimes()
			tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "service_list", ToolCallID: "load-service_list", Payload: `{}`}).Return(tc.result, tc.discoveryError)
			if tc.read {
				tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "service_spec_get", ToolCallID: "load-service_spec_get", Payload: `{"stack_name":"prod","service_name":"worker"}`}).Return(`{"image":"worker:v1"}`, nil)
			}
			var requests []capturedChatRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				requests = append(requests, decodeCapturedChatRequest(t, req))
				switch len(requests) {
				case 1:
					writeChatResponse(t, w, `{"names":["service_list","service_spec_get"]}`, nil)
				case 2:
					writeChatResponse(t, w, "", testToolCalls("service_list", `{}`))
				case 3:
					writeChatResponse(t, w, "", testToolCalls("service_spec_get", `{"stack_name":"prod","service_name":"worker"}`))
				case 4:
					writeChatResponse(t, w, `{"names":["deployment_list"]}`, nil)
				case 5:
					writeChatResponse(t, w, "", testToolCalls("alert_list", `{}`))
				default:
					writeChatResponse(t, w, "done", nil)
				}
			}))
			defer server.Close()
			svc := newAssistantTestService(t, server.URL, serviceStore(t, []servicedomain.Info{{Stack: "prod", Name: "worker"}}), tools, []string{"service_list", "service_spec_get"})
			response := svc.Chat(t.Context(), ChatRequest{Message: "Покажи spec worker"})
			require.Equal(t, StatusCompleted, response.Status, response.ErrorMessage)
			assert.Equal(t, tc.selection, response.Selection != nil)
			for _, request := range requests {
				assert.NotContains(t, capturedToolNames(request), deploymentListToolName)
				assert.NotContains(t, capturedToolNames(request), alertListToolName)
				assert.False(t, requestContains(request, "First use deployment_list"), "guard must not require a forbidden tool")
			}
		})
	}
}

func TestRuntimeCatalogEvidenceRequiresCompleteSuccessfulPages(t *testing.T) {
	first := conversation.ToolCall{Name: "service_list", Arguments: `{}`, Result: `{"services":[{"stack":"prod","name":"worker"}],"has_more":true,"next_offset":1}`}
	last := conversation.ToolCall{Name: "service_list", Arguments: `{"offset":1}`, Result: `{"services":[{"stack":"stage","name":"api"}],"has_more":false}`}
	for _, tc := range []struct {
		name     string
		calls    []conversation.ToolCall
		verified bool
	}{
		{"complete chain", []conversation.ToolCall{first, last}, true},
		{"missing first page", []conversation.ToolCall{last}, false},
		{"missing last page", []conversation.ToolCall{first}, false},
		{"scoped catalog", []conversation.ToolCall{{Name: "service_list", Arguments: `{"stack":"prod"}`, Result: `{"services":[{"stack":"prod","name":"worker"}],"has_more":false}`}}, false},
		{"unknown completeness", []conversation.ToolCall{{Name: "service_list", Arguments: `{}`, Result: `{"services":[{"stack":"prod","name":"worker"}]}`}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := &graphExecutionState{userMessage: "spec worker", relevantServices: []servicedomain.Info{{Stack: "prod", Name: "worker"}}, toolCalls: tc.calls,
				effectiveToolSet: map[string]struct{}{"service_spec_get": {}, deploymentListToolName: {}}}
			assert.Equal(t, tc.verified, unverifiedReadScope(state, llm.ToolCall{Name: "service_spec_get", Arguments: `{"stack_name":"prod","service_name":"worker"}`}) == nil)
			assert.Error(t, unverifiedReadScope(state, llm.ToolCall{Name: deploymentListToolName, Arguments: `{"stack":"prod","service":"worker"}`}), "runtime identity is not failed deployment discovery")
			if len(tc.calls) > 1 {
				state.history = []conversation.Turn{{Role: "assistant", ToolCalls: tc.calls[:1]}}
				state.toolCalls = tc.calls[1:]
				assert.Equal(t, tc.verified, unverifiedReadScope(state, llm.ToolCall{Name: "service_spec_get", Arguments: `{"stack_name":"prod","service_name":"worker"}`}) == nil, "catalog pages may span conversation turns")
			}
		})
	}
}

func TestAssistantScopeDiscoveryGuidanceUsesAllowedCatalog(t *testing.T) {
	tools := NewMockToolExecutor(gomock.NewController(t))
	tools.EXPECT().Definitions().Return(assistantTestToolDefinitions()).AnyTimes()
	tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "service_list", ToolCallID: "load-service_list", Payload: `{}`}).Return(`{"services":[{"stack":"prod","name":"worker"}],"has_more":false}`, nil)
	tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "service_spec_get", ToolCallID: "load-service_spec_get", Payload: `{"stack_name":"prod","service_name":"worker"}`}).Return(`{"image":"worker:v1"}`, nil)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		captured := decodeCapturedChatRequest(t, req)
		requests++
		switch requests {
		case 1:
			writeChatResponse(t, w, `{"names":["service_spec_get"]}`, nil)
		case 2, 4:
			assert.Contains(t, capturedToolNames(captured), serviceListToolName)
			writeChatResponse(t, w, "", testToolCalls("service_spec_get", `{"stack_name":"prod","service_name":"worker"}`))
		case 3:
			assert.True(t, requestContains(captured, "Load service_list and call it unfiltered with {}"))
			assert.False(t, requestContains(captured, "Load deployment_list"))
			writeChatResponse(t, w, "", testToolCalls(serviceListToolName, `{}`))
		default:
			writeChatResponse(t, w, "worker:v1", nil)
		}
	}))
	defer server.Close()
	svc := newAssistantTestService(t, server.URL, serviceStore(t, []servicedomain.Info{{Stack: "prod", Name: "worker"}}), tools, []string{"service_list", "service_spec_get"})
	response := svc.Chat(t.Context(), ChatRequest{Message: "Покажи spec worker"})
	require.Equal(t, StatusCompleted, response.Status, response.ErrorMessage)
	assert.Equal(t, "worker:v1", response.Answer)
	assert.Nil(t, response.Selection)
	assert.Equal(t, 5, requests)
}

func TestReadScopeGuidanceDoesNotRequireUnavailableDiscovery(t *testing.T) {
	for _, tc := range []struct {
		tool, available, want string
	}{
		{"service_spec_get", serviceListToolName, "Load service_list"},
		{deploymentGetToolName, serviceListToolName, "Ask the user"},
		{deploymentGetToolName, deploymentListToolName, "Load deployment_list"},
		{deploymentGetToolName, alertListToolName, "Load alert_list"},
		{"service_spec_get", "service_spec_get", "Ask the user"},
	} {
		t.Run(tc.tool+"/"+tc.available, func(t *testing.T) {
			state := &graphExecutionState{loadableToolSet: map[string]struct{}{tc.available: {}}}
			guidance := readScopeDiscoveryGuidance(state, tc.tool, "worker")
			assert.Contains(t, guidance, tc.want)
			for _, tool := range []string{serviceListToolName, deploymentListToolName, alertListToolName} {
				if tool != tc.available {
					assert.NotContains(t, guidance, tool)
				}
			}
		})
	}
}
