package assistant

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem"
	postmortemmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestPostmortemToolPersistsOneArtifactReply(t *testing.T) {
	var chatCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch chatCalls.Add(1) {
		case 1:
			writeChatResponse(t, w, `{"route":"diagnostics","capabilities":["incident_history"],"operation":null,"scoped_request":""}`, nil)
		case 2:
			writeChatResponse(t, w, "", []map[string]any{modelFunctionToolCall("postmortem-call", "postmortem_generate")})
		default:
			t.Fatal("postmortem terminal tool must not require another model completion")
		}
	}))
	defer server.Close()

	db := testutil.OpenSQLite(t)
	history := conversation.NewSQLHistoryStorage(db)
	_, err := history.SaveTurns(t.Context(), "incident-chat", conversation.SaveOptions{}, conversation.TokenUsage{},
		conversation.Turn{Role: "user", Content: "Investigate api"},
		conversation.Turn{Role: "assistant", Content: "Network failure", ToolCalls: []conversation.ToolCall{{
			Name: "alert_get", Result: `{"id":"alert-1"}`,
		}}},
	)
	require.NoError(t, err)
	require.NoError(t, history.MarkIncidentInvestigation(t.Context(), "incident-chat"))

	postmortemGenerator := postmortem.NewMockGenerator(gomock.NewController(t))
	postmortemGenerator.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(postmortem.Generated{
		Title: "API outage", Summary: "summary", Resources: []postmortemmodel.Resource{{Stack: "prod", Service: "api"}},
		Timeline: []postmortemmodel.TimelineEntry{}, CorrectiveActions: []postmortemmodel.CorrectiveAction{},
		References: postmortemmodel.References{AlertIDs: []string{"alert-1"}, DeploymentIDs: []string{}},
		Markdown:   "# API outage",
	}, conversation.TokenUsage{}, nil)
	postmortemService := postmortem.NewService(
		assistantrepository.NewPostmortemRepository(db), history, postmortemGenerator, db, "Postmortem created.",
	)

	toolExecutor := NewMockToolExecutor(gomock.NewController(t))
	definition := routing.ToolDefinition{
		Name: config.AssistantToolNamePostmortemGenerate, Description: "Generate postmortem",
		ParametersJSONSchema: map[string]any{"type": "object"}, Request: struct{}{},
		Terminal: true, TerminalOnError: true,
	}
	toolExecutor.EXPECT().Definitions().Return([]routing.ToolDefinition{definition}).AnyTimes()
	toolExecutor.EXPECT().Execute(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, request routing.Request) (string, error) {
			assert.Equal(t, "postmortem_generate", request.ToolName)
			execution, ok := routing.ExecutionContextFrom(ctx)
			require.True(t, ok)
			assert.Equal(t, "incident-chat", execution.ConversationID)
			result, generateErr := postmortemService.Generate(ctx, execution.ConversationID, postmortem.CurrentInvestigation{ToolCalls: execution.ToolCalls, Investigated: execution.Investigated})
			if generateErr != nil {
				return "", generateErr
			}
			encoded, marshalErr := json.Marshal(result)
			return string(encoded), marshalErr
		},
	)

	assistantService := newRoutingTestServiceWithHistory(
		t, server.URL, serviceStore(t, nil), toolExecutor,
		[]string{"postmortem_generate"}, history,
	)
	response := assistantService.Chat(t.Context(), ChatRequest{
		ConversationID: "incident-chat", Message: "Составь postmortem",
	})
	require.Equal(t, StatusCompleted, response.Status)
	assert.Equal(t, "Postmortem created.", response.Answer)
	require.Len(t, response.Artifacts, 1)
	assert.Equal(t, conversation.ArtifactTypePostmortem, response.Artifacts[0].Type)
	assert.Equal(t, int64(2), chatCalls.Load())

	chat, found, err := history.ReadChat(t.Context(), "incident-chat")
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, chat.Turns, 4, "the application service reply must not be persisted twice")
	assert.Equal(t, "Составь postmortem", chat.Turns[2].Content)
	assert.Equal(t, "Postmortem created.", chat.Turns[3].Content)
	require.Len(t, chat.Turns[3].Artifacts, 1)
	assert.Equal(t, response.Artifacts[0], chat.Turns[3].Artifacts[0])
}

func TestPostmortemToolFailureDoesNotFallBackToModelGeneration(t *testing.T) {
	var chatCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch chatCalls.Add(1) {
		case 1:
			writeChatResponse(t, w, `{"route":"diagnostics","capabilities":["incident_history"],"operation":null,"scoped_request":""}`, nil)
		case 2:
			writeChatResponse(t, w, "", []map[string]any{modelFunctionToolCall("postmortem-call", "postmortem_generate")})
		default:
			t.Fatal("failed postmortem tool must not fall back to model generation")
		}
	}))
	defer server.Close()

	toolExecutor := NewMockToolExecutor(gomock.NewController(t))
	definition := routing.ToolDefinition{
		Name: config.AssistantToolNamePostmortemGenerate, Description: "Generate postmortem",
		ParametersJSONSchema: map[string]any{"type": "object"}, Request: struct{}{},
		Terminal: true, TerminalOnError: true,
	}
	toolExecutor.EXPECT().Definitions().Return([]routing.ToolDefinition{definition}).AnyTimes()
	toolExecutor.EXPECT().Execute(gomock.Any(), gomock.Any()).Return(
		"", errors.New("postmortem generation did not finish: length"),
	)

	assistantService := newRoutingTestService(
		t, server.URL, serviceStore(t, nil), toolExecutor, []string{"postmortem_generate"},
	)
	response := assistantService.Chat(t.Context(), ChatRequest{Message: "Create a postmortem"})

	require.Equal(t, StatusCompleted, response.Status)
	assert.Equal(t, "Could not create the postmortem. Try again.", response.Answer)
	assert.Empty(t, response.Artifacts)
	assert.Equal(t, int64(2), chatCalls.Load())
}

func TestGeneratePostmortemUpdatesWarmConversationCache(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := conversation.NewSQLHistoryStorage(db)
	_, err := history.SaveTurns(t.Context(), "incident-chat", conversation.SaveOptions{}, conversation.TokenUsage{},
		conversation.Turn{Role: "user", Content: "Investigate api"},
		conversation.Turn{Role: "assistant", Content: "Network failure"},
	)
	require.NoError(t, err)
	require.NoError(t, history.MarkIncidentInvestigation(t.Context(), "incident-chat"))

	generator := postmortem.NewMockGenerator(gomock.NewController(t))
	generator.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(postmortem.Generated{
		Title: "API outage", Summary: "summary", Resources: []postmortemmodel.Resource{{Stack: "prod", Service: "api"}},
		Timeline: []postmortemmodel.TimelineEntry{}, CorrectiveActions: []postmortemmodel.CorrectiveAction{},
		References: postmortemmodel.References{AlertIDs: []string{}, DeploymentIDs: []string{}},
		Markdown:   "# API outage",
	}, conversation.TokenUsage{}, nil)
	postmortemService := postmortem.NewService(
		assistantrepository.NewPostmortemRepository(db), history, generator, db, "Postmortem created.",
	)
	memory := conversation.NewInMemoryStorage(time.Hour, maxConversationTurns)
	chat, found, err := history.ReadChat(t.Context(), "incident-chat")
	require.NoError(t, err)
	require.True(t, found)
	memory.Append(chat.ID, chat.ReadOnly, chat.Turns...)
	service := &Service{
		conversationStorage: memory, postmortems: postmortemService,
		runs: map[string]*chatRun{}, historyLocks: map[string]chan struct{}{},
	}

	result, err := service.GeneratePostmortem(t.Context(), "incident-chat")
	require.NoError(t, err)
	cached, found := memory.Get("incident-chat")
	require.True(t, found)
	require.Len(t, cached.Turns, 3)
	assert.Equal(t, result.Answer, cached.Turns[2].Content)
	assert.Equal(t, []conversation.Artifact{result.Artifact}, cached.Turns[2].Artifacts)
}

func TestGeneratePostmortemRejectsActiveChatRun(t *testing.T) {
	service := &Service{
		conversationStorage: conversation.NewInMemoryStorage(time.Hour, maxConversationTurns),
		runs: map[string]*chatRun{
			"request": newChatRun("request", "incident-chat", "continue", false, false),
		},
		historyLocks: map[string]chan struct{}{},
	}

	_, err := service.GeneratePostmortem(t.Context(), "incident-chat")
	require.ErrorIs(t, err, postmortem.ErrChatBusy)
}
