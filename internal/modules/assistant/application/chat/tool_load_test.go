package chat

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

func TestToolLoadingAttachesCoreDirectlyAndLoadsExtendedByNameOrCategory(t *testing.T) {
	const summary = "List Swarm nodes."
	longDescription := summary + " " + strings.Repeat("машина ", 30) + "detail."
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
			Description: longDescription, ParametersJSONSchema: map[string]any{"type": "object"},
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
				modelToolCall("load-1", engine.ToolLoadToolName, `{"names":["cluster","git_commit_list"]}`),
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

	first := service.Chat(t.Context(), domain.ChatRequest{Message: "Check cluster nodes and recent commits"})
	require.Equal(t, domain.StatusCompleted, first.Status)
	assert.Equal(t, "All nodes are ready.", first.Answer)
	require.Len(t, requests, 3)

	initialTools := capturedToolNames(requests[0])
	assert.Contains(t, initialTools, "target_resolve")
	assert.Contains(t, initialTools, "service_health_get")
	assert.Contains(t, initialTools, engine.ToolLoadToolName)
	assert.Contains(t, initialTools, engine.OperationPrepareToolName)
	assert.NotContains(t, initialTools, engine.OperationBlockedToolName)
	assert.NotContains(t, initialTools, "swarm_node_list", "extended tools must not be attached on turn 1 before loading")
	assert.NotContains(t, initialTools, "git_commit_list")
	catalog := requests[0].Messages[0].Content
	assert.Regexp(t, `\[cluster\]\n[^-\n][^\n]+\n- `, catalog, "explain the category before listing its tools")
	assert.Contains(t, catalog, "swarm_node_list: "+summary+"\n")
	assert.Contains(t, requests[0].Messages[0].Content, "[git]")
	assert.Contains(t, requests[0].Messages[0].Content, "git_commit_list")

	afterLoadTools := capturedToolNames(requests[1])
	assert.Contains(t, afterLoadTools, "swarm_node_list")
	for _, tool := range requests[1].Tools {
		if tool.Function.Name == "swarm_node_list" {
			assert.Equal(t, longDescription, tool.Function.Description)
		}
	}
	assert.Contains(t, afterLoadTools, "docker_network_list")
	assert.Contains(t, afterLoadTools, "git_commit_list")
	assert.Equal(t, []string{"swarm_node_list"}, tools.calls)

	second := service.Chat(t.Context(), domain.ChatRequest{
		ConversationID: first.ConversationID,
		Message:        "Now check networks",
	})
	require.Equal(t, domain.StatusCompleted, second.Status)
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
	require.Len(t, toolNames, engine.MaxToolIterations)

	var requests []capturedChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, decodeCapturedChatRequest(t, r))
		w.Header().Set("Content-Type", "application/json")
		call := len(requests)
		switch {
		case call == 1:
			// Loader-only round must not consume any of the maxToolIterations execution rounds.
			writeChatResponse(t, w, "", []map[string]any{
				modelToolCall("load-1", engine.ToolLoadToolName, `{"names":["swarm_node_list"]}`),
			})
		case call <= engine.MaxToolIterations+1:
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
	response := service.Chat(t.Context(), domain.ChatRequest{Message: "Deep cluster investigation"})
	require.Equal(t, domain.StatusCompleted, response.Status)
	assert.Equal(t, "All 8 execution rounds completed after tool_load.", response.Answer)
	assert.Equal(t, toolNames, tools.calls)
	require.Len(t, requests, engine.MaxToolIterations+2, "1 loader call + MaxToolIterations executions + 1 final answer")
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
				modelToolCall("load-disallowed", engine.ToolLoadToolName, `{"names":["git_commit_list"]}`),
			})
		default:
			writeChatResponse(t, w, "Git commit history is unavailable.", nil)
		}
	}))
	defer server.Close()

	allowed := []string{"target_resolve", "swarm_node_list"}
	service := newRoutingTestService(t, server.URL, serviceStore(t, nil), tools, allowed)
	response := service.Chat(t.Context(), domain.ChatRequest{Message: "Inspect commits", ReadOnly: true})
	require.Equal(t, domain.StatusCompleted, response.Status)
	require.Len(t, requests, 2)

	attached := capturedToolNames(requests[0])
	assert.Contains(t, attached, "target_resolve")
	assert.Contains(t, attached, engine.ToolLoadToolName)
	assert.Contains(t, attached, engine.OperationBlockedToolName)
	assert.NotContains(t, attached, engine.OperationPrepareToolName)
	assert.NotContains(t, attached, "service_health_get", "disallowed core tool must not be attached")
	assert.NotContains(t, attached, "git_commit_list")
	assert.Contains(t, requests[0].Messages[0].Content, "swarm_node_list")
	assert.NotContains(t, requests[0].Messages[0].Content, "git_commit_list", "disallowed extended tool must not appear in catalog")
	assert.NotContains(t, requests[0].Messages[0].Content, "[git]")
	assert.True(t, requestContains(requests[1], "unavailable or disallowed"))
	assert.Empty(t, tools.calls)
}

func TestFailedToolLoadAttemptsConsumeBudgetAndDisableLoaderAfterLimit(t *testing.T) {
	definitions := []routing.ToolDefinition{
		{
			Name: config.AssistantToolNameTargetResolve, Tier: routing.ToolTierCore, Category: "services",
			Description: "Resolve target.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameSwarmNodeList, Category: "cluster",
			Description: "List nodes.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
	}

	t.Run("four sequential unknown tool_load attempts stop offering loader after 3rd and charge 4th", func(t *testing.T) {
		tools := &fakeTools{definitions: definitions, executeResult: `{"nodes":[]}`}
		var requests []capturedChatRequest
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests = append(requests, decodeCapturedChatRequest(t, r))
			w.Header().Set("Content-Type", "application/json")
			call := len(requests)
			switch {
			case call == 1:
				// First load a valid tool so we verify already-attached tools stay usable after limit.
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("load-ok", engine.ToolLoadToolName, `{"names":["swarm_node_list"]}`),
				})
			case call == 2:
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("load-bad-1", engine.ToolLoadToolName, `{"names":["unknown_a"]}`),
				})
			case call == 3:
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("load-bad-2", engine.ToolLoadToolName, `{"names":["unknown_b"]}`),
				})
			case call == 4:
				// 4th attempt after limit is reached must not get a free round and must be rejected.
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("load-bad-3", engine.ToolLoadToolName, `{"names":["unknown_c"]}`),
				})
			case call == 5:
				// Already-attached extended tool remains available.
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("nodes-1", "swarm_node_list", `{}`),
				})
			default:
				writeChatResponse(t, w, "Nodes checked with attached tool.", nil)
			}
		}))
		defer server.Close()

		service := newRoutingTestService(t, server.URL, serviceStore(t, nil), tools, nil)
		response := service.Chat(t.Context(), domain.ChatRequest{Message: "Check nodes"})
		require.Equal(t, domain.StatusCompleted, response.Status)
		require.Len(t, requests, 6)

		// After 3 tool_load attempts (requests[0..2]), requests[3] must not offer tool_load.
		assert.Contains(t, capturedToolNames(requests[0]), engine.ToolLoadToolName)
		assert.Contains(t, capturedToolNames(requests[1]), engine.ToolLoadToolName)
		assert.Contains(t, capturedToolNames(requests[2]), engine.ToolLoadToolName)
		assert.NotContains(t, capturedToolNames(requests[3]), engine.ToolLoadToolName)
		assert.Contains(t, capturedToolNames(requests[3]), "swarm_node_list")
		assert.Contains(t, capturedToolNames(requests[3]), "target_resolve")
		assert.True(t, requestContains(requests[4], "tool_load limit reached"))
		assert.Equal(t, []string{"swarm_node_list"}, tools.calls)
	})

	t.Run("four sequential unknown names cannot exceed maxToolIterations budget", func(t *testing.T) {
		tools := &fakeTools{definitions: definitions}
		var requests []capturedChatRequest
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests = append(requests, decodeCapturedChatRequest(t, r))
			w.Header().Set("Content-Type", "application/json")
			call := len(requests)
			// Keep requesting distinct unknown tool names every turn.
			if call <= engine.MaxToolIterations+engine.MaxToolLoadCallsPerTurn+2 {
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("bad-"+strconv.Itoa(call), engine.ToolLoadToolName, `{"names":["missing_`+strconv.Itoa(call)+`"]}`),
				})
				return
			}
			writeChatResponse(t, w, "Stopped.", nil)
		}))
		defer server.Close()

		service := newRoutingTestService(t, server.URL, serviceStore(t, nil), tools, nil)
		response := service.Chat(t.Context(), domain.ChatRequest{Message: "Load nonexistent tools"})
		require.Equal(t, domain.StatusCompleted, response.Status)
		// 3 free loader attempts + maxToolIterations charged attempts + 1 final forced answer.
		assert.Len(t, requests, engine.MaxToolLoadCallsPerTurn+engine.MaxToolIterations+1)
		assert.NotContains(t, capturedToolNames(requests[3]), engine.ToolLoadToolName)
	})

	t.Run("batch of four unknown tool_load calls consumes an iteration and removes loader", func(t *testing.T) {
		tools := &fakeTools{definitions: definitions, executeResult: `{"ok":true}`}
		var requests []capturedChatRequest
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests = append(requests, decodeCapturedChatRequest(t, r))
			w.Header().Set("Content-Type", "application/json")
			call := len(requests)
			switch {
			case call == 1:
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("b1", engine.ToolLoadToolName, `{"names":["unknown_1"]}`),
					modelToolCall("b2", engine.ToolLoadToolName, `{"names":["unknown_2"]}`),
					modelToolCall("b3", engine.ToolLoadToolName, `{"names":["unknown_3"]}`),
					modelToolCall("b4", engine.ToolLoadToolName, `{"names":["unknown_4"]}`),
				})
			case call <= engine.MaxToolIterations:
				// Only maxToolIterations-1 normal rounds remain because batch 1 consumed 1 iteration.
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("tr-"+strconv.Itoa(call), "target_resolve", `{"query":"q`+strconv.Itoa(call)+`"}`),
				})
			default:
				writeChatResponse(t, w, "Done.", nil)
			}
		}))
		defer server.Close()

		service := newRoutingTestService(t, server.URL, serviceStore(t, nil), tools, nil)
		response := service.Chat(t.Context(), domain.ChatRequest{Message: "Batch unknown loads"})
		require.Equal(t, domain.StatusCompleted, response.Status)
		require.Len(t, requests, engine.MaxToolIterations+1)
		assert.NotContains(t, capturedToolNames(requests[1]), engine.ToolLoadToolName)
		assert.Contains(t, capturedToolNames(requests[1]), "target_resolve")
		assert.True(t, requestContains(requests[1], "tool_load limit reached"))
		// 1 batch consumed 1 iteration, so only MaxToolIterations-1 target_resolve calls fit before forced final answer.
		assert.Len(t, tools.calls, engine.MaxToolIterations-1)
	})
}
