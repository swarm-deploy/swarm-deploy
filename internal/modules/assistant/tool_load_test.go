package assistant

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

func TestToolLoadingAttachesCoreDirectlyAndLoadsExtendedByNameOrCategory(t *testing.T) {
	definitions := []routing.ToolDefinition{
		{
			Name: config.AssistantToolNameTargetResolve, Tier: routing.ToolTierCore, Category: "services",
			Description: "Resolve target.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameServiceHealthGet, Tier: routing.ToolTierCore, Category: "services",
			Description: "Service health.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameSwarmNodeList, Category: "cluster",
			Description: "List Swarm nodes.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameDockerNetworkList, Category: "cluster",
			Description: "List Docker networks.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameGitCommitList, Category: "git",
			Description: "List git commits.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameDeploySyncTrigger, Writable: true, Terminal: true,
			Description: "Trigger sync.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameAssistantPromptInjectionReport, Terminal: true,
			Description: "Report prompt injection.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
	}

	tools := &fakeTools{definitions: definitions, executeResult: `{"ok":true}`}
	var requests []capturedChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, decodeCapturedChatRequest(t, r))
		w.Header().Set("Content-Type", "application/json")
		switch len(requests) {
		case 1:
			// Turn 1, step 1: load one category ("cluster") and one exact name ("git_commit_list").
			writeChatResponse(t, w, "", []map[string]any{
				modelToolCall("load-1", toolLoadName, `{"names":["cluster","git_commit_list"]}`),
			})
		case 2:
			// Turn 1, step 2: execute a loaded extended tool.
			writeChatResponse(t, w, "", []map[string]any{
				modelToolCall("nodes-1", "swarm_node_list", `{}`),
			})
		case 3:
			writeChatResponse(t, w, "All nodes are ready.", nil)
		case 4:
			// Turn 2 (same conversation): previously loaded tools must already be attached without tool_load.
			writeChatResponse(t, w, "Networks checked.", nil)
		default:
			t.Fatalf("unexpected model call %d", len(requests))
		}
	}))
	defer server.Close()

	service := newRoutingTestService(t, server.URL, serviceStore(t, nil), tools, nil)

	first := service.Chat(t.Context(), ChatRequest{Message: "Check cluster nodes and recent commits"})
	require.Equal(t, StatusCompleted, first.Status)
	assert.Equal(t, "All nodes are ready.", first.Answer)
	require.Len(t, requests, 3)

	initialTools := capturedToolNames(requests[0])
	assert.Contains(t, initialTools, "target_resolve")
	assert.Contains(t, initialTools, "service_health_get")
	assert.Contains(t, initialTools, toolLoadName)
	assert.Contains(t, initialTools, operationPrepareName)
	assert.NotContains(t, initialTools, operationBlockedName)
	assert.NotContains(t, initialTools, "swarm_node_list", "extended tools must not be attached on turn 1 before loading")
	assert.NotContains(t, initialTools, "git_commit_list")
	assert.Contains(t, requests[0].Messages[0].Content, "[cluster]")
	assert.Contains(t, requests[0].Messages[0].Content, "swarm_node_list")
	assert.Contains(t, requests[0].Messages[0].Content, "[git]")
	assert.Contains(t, requests[0].Messages[0].Content, "git_commit_list")

	afterLoadTools := capturedToolNames(requests[1])
	assert.Contains(t, afterLoadTools, "swarm_node_list")
	assert.Contains(t, afterLoadTools, "docker_network_list")
	assert.Contains(t, afterLoadTools, "git_commit_list")
	assert.Equal(t, []string{"swarm_node_list"}, tools.calls)

	second := service.Chat(t.Context(), ChatRequest{
		ConversationID: first.ConversationID,
		Message:        "Now check networks",
	})
	require.Equal(t, StatusCompleted, second.Status)
	require.Len(t, requests, 4)
	followUpTools := capturedToolNames(requests[3])
	assert.Contains(t, followUpTools, "swarm_node_list", "loaded extended tools must persist across turns in conversation cache")
	assert.Contains(t, followUpTools, "docker_network_list")
	assert.Contains(t, followUpTools, "git_commit_list")
}

func TestToolLoadDoesNotConsumeToolExecutionIterations(t *testing.T) {
	definitions := toolChainDefinitions()
	definitions = append(definitions, routing.ToolDefinition{
		Name: config.AssistantToolNameSwarmNodeList, Category: "cluster",
		Description: "List nodes.", ParametersJSONSchema: map[string]any{"type": "object"},
	})
	tools := &fakeTools{definitions: definitions, executeResult: `{"ok":true}`}
	toolNames := []string{
		"alert_list", "deployment_list", "deployment_get", "history_event_list",
		"recommendation_list", "git_commit_list", "service_logs_get", "swarm_node_list",
	}
	require.Len(t, toolNames, maxToolIterations)

	var requests []capturedChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, decodeCapturedChatRequest(t, r))
		w.Header().Set("Content-Type", "application/json")
		call := len(requests)
		switch {
		case call == 1:
			// Loader-only round must not consume any of the maxToolIterations execution rounds.
			writeChatResponse(t, w, "", []map[string]any{
				modelToolCall("load-1", toolLoadName, `{"names":["swarm_node_list"]}`),
			})
		case call <= maxToolIterations+1:
			index := call - 2
			writeChatResponse(t, w, "", []map[string]any{
				modelToolCall("exec-"+strconv.Itoa(index+1), toolNames[index], `{"step":`+strconv.Itoa(index+1)+`}`),
			})
		default:
			writeChatResponse(t, w, "All 8 execution rounds completed after tool_load.", nil)
		}
	}))
	defer server.Close()

	service := newRoutingTestService(t, server.URL, serviceStore(t, nil), tools, nil)
	response := service.Chat(t.Context(), ChatRequest{Message: "Deep cluster investigation"})
	require.Equal(t, StatusCompleted, response.Status)
	assert.Equal(t, "All 8 execution rounds completed after tool_load.", response.Answer)
	assert.Equal(t, toolNames, tools.calls)
	require.Len(t, requests, maxToolIterations+2, "1 loader call + maxToolIterations executions + 1 final answer")
}

func TestToolLoadingEnforcesAllowedToolSetAndReadOnlyPolicy(t *testing.T) {
	definitions := []routing.ToolDefinition{
		{
			Name: config.AssistantToolNameTargetResolve, Tier: routing.ToolTierCore, Category: "services",
			Description: "Resolve target.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameServiceHealthGet, Tier: routing.ToolTierCore, Category: "services",
			Description: "Service health.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameSwarmNodeList, Category: "cluster",
			Description: "List nodes.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameGitCommitList, Category: "git",
			Description: "List commits.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameDeploySyncTrigger, Writable: true, Terminal: true,
			Description: "Trigger sync.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
	}

	tools := &fakeTools{definitions: definitions}
	var requests []capturedChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, decodeCapturedChatRequest(t, r))
		w.Header().Set("Content-Type", "application/json")
		switch len(requests) {
		case 1:
			// Attempt to load a disallowed extended tool.
			writeChatResponse(t, w, "", []map[string]any{
				modelToolCall("load-disallowed", toolLoadName, `{"names":["git_commit_list"]}`),
			})
		default:
			writeChatResponse(t, w, "Git commit history is unavailable.", nil)
		}
	}))
	defer server.Close()

	allowed := []string{"target_resolve", "swarm_node_list"}
	service := newRoutingTestService(t, server.URL, serviceStore(t, nil), tools, allowed)
	response := service.Chat(t.Context(), ChatRequest{Message: "Inspect commits", ReadOnly: true})
	require.Equal(t, StatusCompleted, response.Status)
	require.Len(t, requests, 2)

	attached := capturedToolNames(requests[0])
	assert.Contains(t, attached, "target_resolve")
	assert.Contains(t, attached, toolLoadName)
	assert.Contains(t, attached, operationBlockedName)
	assert.NotContains(t, attached, operationPrepareName)
	assert.NotContains(t, attached, "service_health_get", "disallowed core tool must not be attached")
	assert.NotContains(t, attached, "git_commit_list")
	assert.Contains(t, requests[0].Messages[0].Content, "swarm_node_list")
	assert.NotContains(t, requests[0].Messages[0].Content, "git_commit_list", "disallowed extended tool must not appear in catalog")
	assert.True(t, requestContains(requests[1], "unavailable or disallowed"))
	assert.Empty(t, tools.calls)
}
