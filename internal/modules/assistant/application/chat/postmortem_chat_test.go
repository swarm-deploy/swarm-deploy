package chat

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
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/postmortem"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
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
			writeChatResponse(t, w, "", []map[string]any{modelFunctionToolCall("alert-call", "alert_get")})
		case 2:
			writeChatResponse(t, w, "", []map[string]any{modelFunctionToolCall("postmortem-call", "postmortem_generate")})
		default:
			t.Fatal("postmortem terminal tool must not require another model completion")
		}
	}))
	defer server.Close()

	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	_, err := history.SaveTurns(t.Context(), "incident-chat", domain.SaveOptions{}, domain.TokenUsage{},
		domain.Turn{Role: "user", Content: "Investigate api"},
		domain.Turn{Role: "assistant", Content: "Network failure", ToolCalls: []domain.ToolCall{{
			Name: "alert_get", Result: `{"id":"alert-1"}`,
		}}},
	)
	require.NoError(t, err)
	require.NoError(t, history.MarkIncidentInvestigation(t.Context(), "incident-chat"))

	postmortemGenerator := postmortem.NewMockGenerator(gomock.NewController(t))
	postmortemGenerator.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(postmortem.Generated{
		Title: "API outage", Summary: "summary", Resources: []domain.Resource{{Stack: "prod", Service: "api"}},
		Timeline: []domain.TimelineEntry{}, CorrectiveActions: []domain.CorrectiveAction{},
		References: domain.PostmortemReferences{AlertIDs: []string{"alert-1"}, DeploymentIDs: []string{}},
		Markdown:   "# API outage",
	}, domain.TokenUsage{}, nil)
	postmortemService := postmortem.NewService(
		assistantrepository.NewPostmortemRepository(db), history, postmortemGenerator, db, "Postmortem created.",
	)

	toolExecutor := routing.NewMockExecutor(gomock.NewController(t))
	definition := routing.ToolDefinition{
		Name: config.AssistantToolNamePostmortemGenerate, Tier: routing.ToolTierCore,
		Description:          "Generate postmortem",
		ParametersJSONSchema: map[string]any{"type": "object"}, Request: struct{}{},
		Terminal: true, TerminalOnError: true,
	}
	toolExecutor.EXPECT().Definitions().Return([]routing.ToolDefinition{
		definition,
		{Name: config.AssistantToolNameAlertGet, Tier: routing.ToolTierCore, Description: "Get alert"},
	}).AnyTimes()
	toolExecutor.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "alert_get", ToolCallID: "alert-call", Payload: "{}"}).
		Return(`{"alert":{"id":"alert-2"}}`, nil)
	toolExecutor.EXPECT().Execute(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, request routing.Request) (string, error) {
			assert.Equal(t, "postmortem_generate", request.ToolName)
			execution, ok := routing.ExecutionContextFrom(ctx)
			require.True(t, ok)
			assert.Equal(t, "incident-chat", execution.ConversationID)
			require.Len(t, execution.ToolCalls, 1)
			assert.Equal(t, "alert_get", execution.ToolCalls[0].Name)
			assert.Equal(t, `{"alert":{"id":"alert-2"}}`, execution.ToolCalls[0].Result)
			result, generateErr := postmortemService.Generate(ctx, execution.ConversationID, domain.CurrentInvestigation{ToolCalls: execution.ToolCalls, Investigated: execution.Investigated})
			if generateErr != nil {
				return "", generateErr
			}
			encoded, marshalErr := json.Marshal(result)
			return string(encoded), marshalErr
		},
	)

	assistantService := newRoutingTestServiceWithHistory(
		t, server.URL, serviceStore(t, nil), toolExecutor,
		[]string{"alert_get", "postmortem_generate"}, history,
	)
	response := assistantService.Chat(t.Context(), domain.ChatRequest{
		ConversationID: "incident-chat", Message: "Составь postmortem",
	})
	require.Equal(t, domain.StatusCompleted, response.Status)
	assert.Equal(t, "Postmortem created.", response.Answer)
	require.Len(t, response.Artifacts, 1)
	assert.Equal(t, domain.ArtifactTypePostmortem, response.Artifacts[0].Type)
	assert.Equal(t, int64(2), chatCalls.Load())
	require.Len(t, response.Activity, 1)
	assert.Equal(t, "alert_get", response.Activity[0].Tool)
	assert.Equal(t, "1", response.Activity[0].ID)
	require.NotNil(t, response.Activity[0].DurationMS)
	reopened, _, err := assistantService.GetChat(t.Context(), "incident-chat")
	require.NoError(t, err)
	require.Len(t, reopened.Messages, 4)
	assert.Equal(t, response.Activity, reopened.Messages[3].Activity)

	chat, found, err := history.ReadChat(t.Context(), "incident-chat")
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, chat.Turns, 4, "the application service reply must not be persisted twice")
	assert.Equal(t, "Составь postmortem", chat.Turns[2].Content)
	assert.Equal(t, "Postmortem created.", chat.Turns[3].Content)
	require.Len(t, chat.Turns[3].Artifacts, 1)
	assert.Equal(t, response.Artifacts[0], chat.Turns[3].Artifacts[0])
}

func TestGetChatDuringPostmortemCommit(t *testing.T) {
	question := domain.Turn{Role: "user", Content: "Create a postmortem"}
	reply := domain.Turn{
		Sequence: 1, Role: "assistant", Content: "Postmortem created.",
		Artifacts: []domain.Artifact{{Type: domain.ArtifactTypePostmortem, ID: "report"}},
	}
	for _, tc := range []struct {
		name         string
		replyVisible bool
	}{
		{name: "run finishes after the database snapshot"},
		{name: "reply commits before the run finishes", replyVisible: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := domain.NewMockConversationHistoryRepository(gomock.NewController(t))
			service := &Service{
				config:              Config{Localizer: testAssistantTexts(t, "en")},
				conversationHistory: history, runs: newRunManager(), historyLocks: newHistoryLocker(),
			}
			run := newChatRun("request", "chat", question, false, false)
			run.markStarted(nil)
			service.runs.runs[run.requestID] = run
			history.EXPECT().ReadChat(gomock.Any(), "chat").DoAndReturn(func(context.Context, string) (domain.Chat, bool, error) {
				stored := domain.Chat{ID: "chat", Turns: []domain.Turn{question}}
				if tc.replyVisible {
					stored.Turns = append(stored.Turns, reply)
				} else {
					// The tool can commit independently of the chat history lock.
					run.complete(reply, &reply.Sequence, nil)
				}
				return stored, true, nil
			})

			chat, found, err := service.GetChat(t.Context(), "chat")
			require.NoError(t, err)
			require.True(t, found)
			if tc.replyVisible {
				require.Len(t, chat.Messages, 2)
				assert.Equal(t, reply.Artifacts, chat.Messages[1].Artifacts)
				assert.Nil(t, chat.ActiveRequest, "polling would append the same reply twice")
				return
			}
			require.Len(t, chat.Messages, 1)
			require.NotNil(t, chat.ActiveRequest)
			pending := service.runs.get(chat.ActiveRequest.RequestID)
			require.NotNil(t, pending)
			final := awaitRun(t.Context(), pending, time.Second, service.config.Localizer)
			assert.Equal(t, domain.StatusCompleted, final.Status)
			assert.Equal(t, reply.Artifacts, final.Artifacts)
		})
	}
}

func TestPostmortemToolFailureDoesNotFallBackToModelGeneration(t *testing.T) {
	var chatCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch chatCalls.Add(1) {
		case 1:
			writeChatResponse(t, w, "", []map[string]any{modelFunctionToolCall("postmortem-call", "postmortem_generate")})
		default:
			t.Fatal("failed postmortem tool must not fall back to model generation")
		}
	}))
	defer server.Close()

	toolExecutor := routing.NewMockExecutor(gomock.NewController(t))
	definition := routing.ToolDefinition{
		Name: config.AssistantToolNamePostmortemGenerate, Tier: routing.ToolTierCore,
		Description:          "Generate postmortem",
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
	response := assistantService.Chat(t.Context(), domain.ChatRequest{Message: "Create a postmortem"})

	require.Equal(t, domain.StatusCompleted, response.Status)
	assert.Equal(t, "Could not create the postmortem. Try again.", response.Answer)
	assert.Empty(t, response.Artifacts)
	assert.Equal(t, int64(1), chatCalls.Load())
}

func TestGeneratePostmortemUpdatesWarmConversationCache(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	_, err := history.SaveTurns(t.Context(), "incident-chat", domain.SaveOptions{}, domain.TokenUsage{},
		domain.Turn{Role: "user", Content: "Investigate api"},
		domain.Turn{Role: "assistant", Content: "Network failure"},
	)
	require.NoError(t, err)
	require.NoError(t, history.MarkIncidentInvestigation(t.Context(), "incident-chat"))

	generator := postmortem.NewMockGenerator(gomock.NewController(t))
	generator.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(postmortem.Generated{
		Title: "API outage", Summary: "summary", Resources: []domain.Resource{{Stack: "prod", Service: "api"}},
		Timeline: []domain.TimelineEntry{}, CorrectiveActions: []domain.CorrectiveAction{},
		References: domain.PostmortemReferences{AlertIDs: []string{}, DeploymentIDs: []string{}},
		Markdown:   "# API outage",
	}, domain.TokenUsage{}, nil)
	postmortemService := postmortem.NewService(
		assistantrepository.NewPostmortemRepository(db), history, generator, db, "Postmortem created.",
	)
	memory := assistantrepository.NewInMemoryConversationStorage(time.Hour, MaxConversationTurns)
	chat, found, err := history.ReadChat(t.Context(), "incident-chat")
	require.NoError(t, err)
	require.True(t, found)
	memory.Replace(chat.ID, chat.ReadOnly, chat.Turns)
	service := &Service{
		conversationStorage: memory, postmortems: postmortemService,
		runs: newRunManager(), historyLocks: newHistoryLocker(),
	}

	result, err := service.GeneratePostmortem(t.Context(), "incident-chat")
	require.NoError(t, err)
	cached, found := memory.Get("incident-chat")
	require.True(t, found)
	require.Len(t, cached.Turns, 3)
	assert.Equal(t, result.Answer, cached.Turns[2].Content)
	assert.Equal(t, []domain.Artifact{result.Artifact}, cached.Turns[2].Artifacts)
}

func TestGeneratePostmortemRejectsActiveChatRun(t *testing.T) {
	runs := newRunManager()
	runs.runs["request"] = newChatRun("request", "incident-chat", domain.Turn{Role: "user", Content: "continue"}, false, false)
	service := &Service{
		conversationStorage: assistantrepository.NewInMemoryConversationStorage(time.Hour, MaxConversationTurns),
		runs:                runs,
		historyLocks:        newHistoryLocker(),
	}

	_, err := service.GeneratePostmortem(t.Context(), "incident-chat")
	require.ErrorIs(t, err, domain.ErrChatBusy)
}
