package chat

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"go.uber.org/mock/gomock"
)

func TestAssistantMarksIncidentInvestigationAfterToolExecution(t *testing.T) {
	testCases := []struct {
		name         string
		allowedTools []string
		toolNames    []string
		execute      []string
		executeError bool
		want         bool
	}{
		{
			name:         "successful diagnostic tool",
			allowedTools: []string{"alert_list", "alert_get"},
			toolNames:    []string{"alert_get"}, execute: []string{"alert_get"}, want: true,
		},
		{
			name:         "failed diagnostic tool",
			allowedTools: []string{"alert_list", "alert_get"},
			toolNames:    []string{"alert_get"}, execute: []string{"alert_get"}, executeError: true, want: true,
		},
		{
			name:         "diagnostic tool rejected before execution",
			allowedTools: []string{"deployment_list"},
			toolNames:    []string{"alert_get"}, want: false,
		},
		{
			name:         "ordinary tool",
			allowedTools: []string{"alert_list", "alert_get"},
			toolNames:    []string{"alert_list"}, execute: []string{"alert_list"}, want: false,
		},
		{
			name:         "multiple ordinary tools",
			allowedTools: []string{"alert_list", "deployment_list"},
			toolNames:    []string{"alert_list", "deployment_list"},
			execute:      []string{"alert_list", "deployment_list"},
			want:         false,
		},
		{
			name:         "diagnostic tool among ordinary tools",
			allowedTools: []string{"alert_list", "alert_get", "deployment_list"},
			toolNames:    []string{"alert_list", "alert_get", "deployment_list"},
			execute:      []string{"alert_list", "alert_get", "deployment_list"},
			want:         true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			controller := gomock.NewController(t)
			toolExecutor := routing.NewMockExecutor(controller)
			toolExecutor.EXPECT().Definitions().Return([]routing.ToolDefinition{
				{Name: config.AssistantToolNameAlertList, Tier: routing.ToolTierCore, ParametersJSONSchema: map[string]any{"type": "object"}},
				{Name: config.AssistantToolNameAlertGet, Tier: routing.ToolTierCore, ParametersJSONSchema: map[string]any{"type": "object"},
					IncidentInvestigation: true},
				{Name: config.AssistantToolNameDeploymentList, Tier: routing.ToolTierCore, ParametersJSONSchema: map[string]any{"type": "object"}},
			}).AnyTimes()
			for _, toolName := range testCase.execute {
				call := toolExecutor.EXPECT().Execute(gomock.Any(), routing.Request{
					ToolName: toolName, ToolCallID: "call-" + toolName, Payload: `{}`,
				})
				if testCase.executeError {
					call.Return("", errors.New("diagnostic source unavailable"))
				} else {
					call.Return(`{"ok":true}`, nil)
				}
			}

			requestCount := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requestCount++
				w.Header().Set("Content-Type", "application/json")
				switch requestCount {
				case 1:
					calls := make([]map[string]any, 0, len(testCase.toolNames))
					for _, toolName := range testCase.toolNames {
						calls = append(calls, modelFunctionToolCall("call-"+toolName, toolName))
					}
					writeChatResponse(t, w, "", calls)
				default:
					writeChatResponse(t, w, "final answer", nil)
				}
			}))
			defer server.Close()

			history := newSQLHistory(t)
			service := newRoutingTestServiceWithHistory(
				t, server.URL, serviceStore(t, nil), toolExecutor, testCase.allowedTools, history,
			)
			response := service.Chat(t.Context(), domain.ChatRequest{Message: "Investigate the incident"})
			require.Equal(t, domain.StatusCompleted, response.Status)
			chat, found, err := history.ReadChat(t.Context(), response.ConversationID)
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, testCase.want, chat.IncidentInvestigation)
		})
	}
}

func TestAssistantPreservesIncidentInvestigationWhenGraphFailsAfterToolExecution(t *testing.T) {
	controller := gomock.NewController(t)
	toolExecutor := routing.NewMockExecutor(controller)
	toolExecutor.EXPECT().Definitions().Return([]routing.ToolDefinition{{
		Name: config.AssistantToolNameAlertGet, Tier: routing.ToolTierCore, ParametersJSONSchema: map[string]any{"type": "object"},
		IncidentInvestigation: true,
	}}).AnyTimes()
	toolExecutor.EXPECT().Execute(gomock.Any(), routing.Request{
		ToolName: "alert_get", ToolCallID: "call-alert_get", Payload: `{}`,
	}).Return(`{"ok":true}`, nil)

	requestCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requestCount++
		w.Header().Set("Content-Type", "application/json")
		switch requestCount {
		case 1:
			writeChatResponse(t, w, "", []map[string]any{modelFunctionToolCall("call-alert_get", "alert_get")})
		default:
			http.Error(w, "provider unavailable", http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	history := newSQLHistory(t)
	service := newRoutingTestServiceWithHistory(t, server.URL, serviceStore(t, nil), toolExecutor, nil, history)
	response := service.Chat(t.Context(), domain.ChatRequest{Message: "Investigate the incident"})
	require.Equal(t, domain.StatusFailed, response.Status)
	chat, found, err := history.ReadChat(t.Context(), response.ConversationID)
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, chat.IncidentInvestigation)
}

func TestAssistantToolExecutionRounds(t *testing.T) {
	testCases := []struct {
		name      string
		toolNames []string
	}{
		{name: "one round followed by final response", toolNames: []string{"alert_list"}},
		{name: "three rounds followed by final response", toolNames: []string{
			"alert_list", "deployment_list", "deployment_get",
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			controller := gomock.NewController(t)
			toolExecutor := routing.NewMockExecutor(controller)
			toolExecutor.EXPECT().Definitions().Return(toolChainDefinitions()).AnyTimes()
			var previousCall *gomock.Call
			for index, toolName := range testCase.toolNames {
				round := strconv.Itoa(index + 1)
				request := routing.Request{ToolName: toolName, ToolCallID: "tool-" + round, Payload: `{"round":` + round + `}`}
				executeCall := toolExecutor.EXPECT().Execute(gomock.Any(), request).
					Return(`{"round":`+round+`}`, nil)
				if previousCall != nil {
					executeCall.After(previousCall)
				}
				previousCall = executeCall
			}

			var requests []capturedChatRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				requests = append(requests, decodeCapturedChatRequest(t, req))
				w.Header().Set("Content-Type", "application/json")
				call := len(requests)
				switch {
				case call <= len(testCase.toolNames):
					index := call - 1
					round := strconv.Itoa(index + 1)
					writeChatResponse(t, w, "", []map[string]any{{
						"id": "tool-" + round, "type": "function",
						"function": map[string]any{
							"name": testCase.toolNames[index], "arguments": `{"round":` + round + `}`,
						},
					}})
				default:
					writeChatResponse(t, w, "final answer", nil)
				}
			}))
			defer server.Close()

			assistantService := newRoutingTestService(t, server.URL, serviceStore(t, nil), toolExecutor, nil)
			response := assistantService.Chat(context.Background(), domain.ChatRequest{Message: "Investigate the deployment"})

			require.Equal(t, domain.StatusCompleted, response.Status)
			assert.Equal(t, "final answer", response.Answer)
			require.Len(t, requests, len(testCase.toolNames)+1)
			finalRequest := requests[len(requests)-1]
			if len(testCase.toolNames) == engine.MaxToolIterations {
				assert.Empty(t, finalRequest.Tools)
				assert.True(t, requestContains(finalRequest, engine.ToolLimitFinalAnswer))
			} else {
				assert.NotEmpty(t, finalRequest.Tools)
				assert.False(t, requestContains(finalRequest, engine.ToolLimitFinalAnswer))
			}
		})
	}
}

func TestAssistantToolExecutionLimitDoesNotExecuteBeyondBudget(t *testing.T) {
	controller := gomock.NewController(t)
	toolExecutor := routing.NewMockExecutor(controller)
	toolExecutor.EXPECT().Definitions().Return(toolChainDefinitions()).AnyTimes()
	toolNames := []string{
		"alert_list", "deployment_list", "deployment_get",
		"history_event_list", "recommendation_list", "git_commit_list",
		"service_logs_get", "service_task_list",
	}
	require.Len(t, toolNames, engine.MaxToolIterations)
	var previous *gomock.Call
	for index, name := range toolNames {
		round := strconv.Itoa(index + 1)
		call := toolExecutor.EXPECT().Execute(
			gomock.Any(),
			routing.Request{ToolName: name, ToolCallID: "tool-limit-" + round, Payload: `{"round":` + round + `}`},
		).Return(`{"step":`+round+`}`, nil)
		if previous != nil {
			call.After(previous)
		}
		previous = call
	}

	var requests []capturedChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests = append(requests, decodeCapturedChatRequest(t, req))
		w.Header().Set("Content-Type", "application/json")
		call := len(requests)
		switch {
		case call <= engine.MaxToolIterations:
			index := call - 1
			round := strconv.Itoa(index + 1)
			writeChatResponse(t, w, "", []map[string]any{{
				"id": "tool-limit-" + round, "type": "function",
				"function": map[string]any{"name": toolNames[index], "arguments": `{"round":` + round + `}`},
			}})
		default:
			writeChatResponse(t, w, "", []map[string]any{modelFunctionToolCall("forbidden-extra", "alert_get")})
		}
	}))
	defer server.Close()

	assistantService := newRoutingTestService(t, server.URL, serviceStore(t, nil), toolExecutor, nil)
	response := assistantService.Chat(context.Background(), domain.ChatRequest{Message: "Investigate the deployment"})

	require.Equal(t, domain.StatusCompleted, response.Status)
	assert.Contains(t, response.Answer, "I reached the tool execution limit")
	require.Len(t, requests, engine.MaxToolIterations+1,
		"bounded tool-generating completions and one finalization are expected")
	assert.Empty(t, requests[engine.MaxToolIterations].Tools)
	assert.True(t, requestContains(requests[engine.MaxToolIterations], engine.ToolLimitFinalAnswer))
}

func TestAssistantAlertDeploymentToolChain(t *testing.T) {
	const alertResult = `{"alerts":[{"id":"alert-7","status":"open","kind":"sync_failed","resource_type":"stack","resource_id":"infra-monitoring","title":"Synchronization failed","updated_at":"2026-10-11T12:00:00Z","deployment_id":"deploy-42","error_code":"apply_failed"}]}`
	const deploymentResult = `{"deployment":{"id":"deploy-42","stack":"infra-monitoring","status":"failed","phase":"apply","apply_status":"failed","error_code":"apply_failed","error_diagnostic":"network monitor-overlay not found"}}`

	controller := gomock.NewController(t)
	toolExecutor := routing.NewMockExecutor(controller)
	toolExecutor.EXPECT().Definitions().Return(toolChainDefinitions()).AnyTimes()
	gomock.InOrder(
		toolExecutor.EXPECT().Execute(gomock.Any(), routing.Request{
			ToolName:   "alert_list",
			ToolCallID: "alert-list-1",
			Payload:    `{"status":"open","kind":"sync_failed","resource_type":"stack","resource_id":"infra-monitoring","limit":5}`,
		}).Return(alertResult, nil),
		toolExecutor.EXPECT().Execute(gomock.Any(), routing.Request{
			ToolName:   "deployment_get",
			ToolCallID: "deployment-get-1",
			Payload:    `{"id":"deploy-42"}`,
		}).Return(deploymentResult, nil),
	)

	var requests []capturedChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests = append(requests, decodeCapturedChatRequest(t, req))
		w.Header().Set("Content-Type", "application/json")
		switch len(requests) {
		case 1:
			writeChatResponse(t, w, "", []map[string]any{{
				"id": "alert-list-1", "type": "function", "function": map[string]any{
					"name":      "alert_list",
					"arguments": `{"status":"open","kind":"sync_failed","resource_type":"stack","resource_id":"infra-monitoring","limit":5}`,
				},
			}})
		case 2:
			writeChatResponse(t, w, "", []map[string]any{{
				"id": "deployment-get-1", "type": "function", "function": map[string]any{
					"name": "deployment_get", "arguments": `{"id":"deploy-42"}`,
				},
			}})
		default:
			writeChatResponse(t, w, "Деплой infra-monitoring упал на этапе apply: сеть monitor-overlay не найдена.", nil)
		}
	}))
	defer server.Close()

	assistantService := newRoutingTestService(t, server.URL, serviceStore(t, []servicedomain.Info{
		{Name: "monitor", Stack: "infra-monitoring"},
	}), toolExecutor, nil)
	response := assistantService.Chat(context.Background(), domain.ChatRequest{Message: "Почему упал деплой infra-monitoring?"})

	require.Equal(t, domain.StatusCompleted, response.Status)
	assert.Contains(t, response.Answer, "monitor-overlay")
	require.Len(t, requests, 3)
	assert.True(t, requestContains(requests[1], alertResult), "alert result must reach the deployment selection completion")
	assert.True(t, requestContains(requests[2], deploymentResult), "deployment diagnostics must reach final generation")
	assert.False(t, requestCallsTool(requests, "alert_get"), "compact alert correlation must not require alert_get")
}

func TestAssistantAlertWithoutDeploymentDoesNotInventAttempt(t *testing.T) {
	const alertResult = `{"alerts":[{"id":"alert-prep","status":"open","kind":"sync_failed","resource_type":"stack","resource_id":"infra-monitoring","title":"Preparation failed","updated_at":"2026-10-11T12:00:00Z","error_code":"prepare_failed"}]}`

	controller := gomock.NewController(t)
	toolExecutor := routing.NewMockExecutor(controller)
	toolExecutor.EXPECT().Definitions().Return(toolChainDefinitions()).AnyTimes()
	toolExecutor.EXPECT().Execute(gomock.Any(), routing.Request{
		ToolName:   "alert_list",
		ToolCallID: "alert-list-1",
		Payload:    `{"status":"open","resource_id":"infra-monitoring"}`,
	}).Return(alertResult, nil)

	var requests []capturedChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests = append(requests, decodeCapturedChatRequest(t, req))
		w.Header().Set("Content-Type", "application/json")
		switch len(requests) {
		case 1:
			writeChatResponse(t, w, "", []map[string]any{{
				"id": "alert-list-1", "type": "function", "function": map[string]any{
					"name": "alert_list", "arguments": `{"status":"open","resource_id":"infra-monitoring"}`,
				},
			}})
		default:
			writeChatResponse(t, w, "Сбой произошёл при подготовке; deployment_id отсутствует, поэтому попытка деплоя не создавалась.", nil)
		}
	}))
	defer server.Close()

	assistantService := newRoutingTestService(t, server.URL, serviceStore(t, nil), toolExecutor, nil)
	response := assistantService.Chat(context.Background(), domain.ChatRequest{Message: "Почему упал деплой infra-monitoring?"})

	require.Equal(t, domain.StatusCompleted, response.Status)
	assert.Contains(t, response.Answer, "попытка деплоя не создавалась")
	require.Len(t, requests, 2)
	assert.False(t, requestCallsTool(requests, "deployment_get"))
	assert.True(t, requestContains(requests[1], alertResult))
}

func toolChainDefinitions() []routing.ToolDefinition {
	names := []string{
		"alert_list", "alert_get", "deployment_list", "deployment_get",
		"history_event_list", "recommendation_list", "git_commit_list",
		"service_logs_get", "service_task_list",
	}
	definitions := make([]routing.ToolDefinition, 0, len(names))
	for _, name := range names {
		definitions = append(definitions, routing.ToolDefinition{
			Name: config.AssistantToolName(name), Tier: routing.ToolTierCore, ParametersJSONSchema: map[string]any{"type": "object"},
		})
	}
	return definitions
}

func requestCallsTool(requests []capturedChatRequest, toolName string) bool {
	for _, request := range requests {
		for _, message := range request.Messages {
			for _, call := range message.ToolCalls {
				if call.Function.Name == toolName {
					return true
				}
			}
		}
	}
	return false
}
