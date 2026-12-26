package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/postmortem"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestOperationPrepareAcceptsExplicitStackAndServiceWithoutLiteralSubstring(t *testing.T) {
	tools := &fakeTools{
		definitions:   assistantTestToolDefinitions(),
		executeResult: `{"stack":"infra-db","service":"postgres-primary","replicas":1}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		writeChatResponse(t, w, "", []map[string]any{
			modelToolCall(
				"op-1", engine.OperationPrepareToolName,
				`{"type":"service_restart_trigger","stack":"infra-db","service":"postgres-primary"}`,
			),
		})
	}))
	defer server.Close()

	service := newRoutingTestService(t, server.URL, serviceStore(t, []servicedomain.Info{
		{Stack: "infra-db", Name: "postgres-primary"},
	}), tools, nil)

	// Natural-language prompt does not contain the literal "infra-db/postgres-primary".
	first := service.Chat(t.Context(), domain.ChatRequest{Message: "Перезапусти базу"})
	require.Equal(t, domain.StatusCompleted, first.Status)
	assert.Equal(t, "Restart `postgres-primary` in stack `infra-db`?", first.Answer)
	require.NotNil(t, first.Selection)
	assert.Empty(t, tools.calls)

	confirmed := service.Chat(t.Context(), domain.ChatRequest{ConversationID: first.ConversationID, Message: "да"})
	require.Equal(t, domain.StatusCompleted, confirmed.Status)
	assert.Contains(t, confirmed.Answer, "Service restart completed successfully")
	assert.Equal(t, []string{string(config.AssistantToolNameServiceRestartTrigger)}, tools.calls)
}

func TestReasoningEffortPropagationAndPostmortemBudget(t *testing.T) {
	t.Run("chat completion sends reasoning_effort", func(t *testing.T) {
		var captured []capturedChatRequest
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			captured = append(captured, decodeCapturedChatRequest(t, r))
			w.Header().Set("Content-Type", "application/json")
			writeChatResponse(t, w, "Healthy.", nil)
		}))
		defer server.Close()

		service := newTestChatService(Config{
			Localizer:               testAssistantTexts(t, "en"),
			SystemTimezone:          time.UTC,
			Enabled:                 true,
			ModelName:               "qwen-reasoning",
			Temperature:             0.2,
			MaxTokens:               1024,
			ReasoningEffort:         "low",
			ConversationInMemoryTTL: time.Hour,
		}, newTestConversationStorage(), serviceStore(t, nil),
			newTestModelProvider(server.URL, "", ""),
			&fakeTools{definitions: assistantTestToolDefinitions()}, &dispatcher.NopDispatcher{}, metrics.NopAssistant{})

		resp := service.Chat(t.Context(), domain.ChatRequest{Message: "Status check"})
		require.Equal(t, domain.StatusCompleted, resp.Status)
		require.Len(t, captured, 1)
		assert.Equal(t, "low", captured[0].ReasoningEffort)
	})

	t.Run("postmortem generator propagates reasoningEffort and generous MaxTokens", func(t *testing.T) {
		completer := &recordingCompleter{response: domain.CompletionResponse{
			Content: `{"title":"API outage","summary":"API crashed.","resources":[],"impact":"Downtime",` +
				`"timeline":[{"at":null,"description":"API crashed","assumption":false}],` +
				`"root_cause":"OOM","resolution":"Increased memory","corrective_actions":[],` +
				`"references":{"alert_ids":[],"deployment_ids":[]},` +
				`"incident_started_at":null,"incident_ended_at":null}`,
		}}
		renderer, renderErr := postmortem.NewMarkdownRenderer(testAssistantTexts(t, "en").Text)
		require.NoError(t, renderErr)
		generator := postmortem.NewProviderGenerator(completer, "qwen-reasoning", 512, "low", "English", renderer)
		_, _, err := generator.Generate(t.Context(), postmortem.Evidence{
			Messages: []postmortem.EvidenceMessage{{Role: "user", Content: "API crashed"}},
		})
		require.NoError(t, err)
		require.Len(t, completer.requests, 1)
		assert.Equal(t, "low", completer.requests[0].ReasoningEffort)
		assert.GreaterOrEqual(t, completer.requests[0].MaxTokens, 4096)
	})
}

func TestReadOnlyAmbiguousTargetReturnsPersistedServiceSelection(t *testing.T) {
	definitions := []routing.ToolDefinition{
		{
			Name: config.AssistantToolNameTargetResolve, Tier: routing.ToolTierCore, Category: "services",
			Description: "Resolve target.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameServiceSpecGet, Tier: routing.ToolTierCore, Category: "services",
			Description: "Service spec.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
		{
			Name: config.AssistantToolNameDockerEventList, Tier: routing.ToolTierCore, Category: "events",
			Description: "Docker events.", ParametersJSONSchema: map[string]any{"type": "object"},
		},
	}

	ambiguousPayload := `{"query":"whoami","status":"ambiguous","candidates":[` +
		`{"stack":"testenv-other","service":"whoami","full_name":"testenv-other_whoami"},` +
		`{"stack":"testenv-whoami","service":"whoami","full_name":"testenv-whoami_whoami"}]}`

	t.Run("attaches selection when turn ends after ambiguous target_resolve", func(t *testing.T) {
		toolsStub := &fakeTools{
			definitions:   definitions,
			executeResult: ambiguousPayload,
		}
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Content-Type", "application/json")
			if calls == 1 {
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("tr-1", "target_resolve", `{"query":"whoami"}`),
				})
				return
			}
			writeChatResponse(t, w, "Which whoami service do you mean?", nil)
		}))
		defer server.Close()

		history := assistantrepository.NewConversationHistoryRepository(testutil.OpenSQLite(t))
		service := newRoutingTestServiceWithHistory(t, server.URL, serviceStore(t, nil), toolsStub, nil, history)
		response := service.Chat(t.Context(), domain.ChatRequest{Message: "Show whoami spec"})
		require.Equal(t, domain.StatusCompleted, response.Status)
		require.NotNil(t, response.Selection)
		assert.Equal(t, []domain.SelectionOption{
			{Label: "whoami", Description: "testenv-other", Value: "testenv-other/whoami"},
			{Label: "whoami", Description: "testenv-whoami", Value: "testenv-whoami/whoami"},
		}, response.Selection.Options)

		chat, found, err := service.GetChat(t.Context(), response.ConversationID)
		require.NoError(t, err)
		require.True(t, found)
		require.Len(t, chat.Messages, 2)
		require.NotNil(t, chat.Messages[1].Selection)
		assert.Equal(t, response.Selection.Options, chat.Messages[1].Selection.Options)
	})

	t.Run("omits selection when model continues with scoped reads after target_resolve", func(t *testing.T) {
		toolsStub := &fakeTools{
			definitions: definitions,
			executeFunc: func(req routing.Request) (string, error) {
				if req.ToolName == "target_resolve" {
					return ambiguousPayload, nil
				}
				return `{"image":"traefik/whoami:v1.11.0"}`, nil
			},
		}
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Content-Type", "application/json")
			switch calls {
			case 1:
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("tr-1", "target_resolve", `{"query":"whoami"}`),
				})
			case 2:
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("spec-1", "service_spec_get", `{"stack_name":"testenv-whoami","service_name":"whoami"}`),
				})
			default:
				writeChatResponse(t, w, "Checked both services.", nil)
			}
		}))
		defer server.Close()

		service := newRoutingTestService(t, server.URL, serviceStore(t, nil), toolsStub, nil)
		response := service.Chat(t.Context(), domain.ChatRequest{Message: "Show all whoami specs"})
		require.Equal(t, domain.StatusCompleted, response.Status)
		assert.Nil(t, response.Selection)
	})

	t.Run("attaches selection when docker_event_list returns AmbiguousServiceTargetError", func(t *testing.T) {
		toolsStub := &fakeTools{
			definitions: definitions,
			executeFunc: func(routing.Request) (string, error) {
				return "", &tools.AmbiguousServiceTargetError{
					Query:      "whoami",
					Candidates: []string{"testenv-other/whoami", "testenv-whoami/whoami"},
				}
			},
		}
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Content-Type", "application/json")
			if calls == 1 {
				writeChatResponse(t, w, "", []map[string]any{
					modelToolCall("ev-1", "docker_event_list", `{"service_names":["whoami"]}`),
				})
				return
			}
			writeChatResponse(t, w, "Which whoami stack do you mean?", nil)
		}))
		defer server.Close()

		service := newRoutingTestService(t, server.URL, serviceStore(t, nil), toolsStub, nil)
		response := service.Chat(t.Context(), domain.ChatRequest{Message: "Show Docker events for whoami"})
		require.Equal(t, domain.StatusCompleted, response.Status)
		require.NotNil(t, response.Selection)
		assert.Equal(t, []domain.SelectionOption{
			{Label: "whoami", Description: "testenv-other", Value: "testenv-other/whoami"},
			{Label: "whoami", Description: "testenv-whoami", Value: "testenv-whoami/whoami"},
		}, response.Selection.Options)
	})
}

type recordingCompleter struct {
	response domain.CompletionResponse
	requests []domain.CompletionRequest
}

func (c *recordingCompleter) Complete(
	_ context.Context, request domain.CompletionRequest,
) (domain.CompletionResponse, error) {
	c.requests = append(c.requests, request)
	return c.response, nil
}
