package assistant

import (
	"context"
	"encoding/json/v2"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/router"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	servicemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestRoutingEvalOperationContractRejectsInvalidArguments(t *testing.T) {
	for _, raw := range []string{
		`{"stack_name":"api","service_name":"api","replicas":2}`,
		`{"stack":"prod","service":"api"}`, `{"target":""}`, `{"replicas":2}`, `null`,
		`{"target":"api","replicas":-1}`, `{"target":"api","replicas":0}`,
		`{"target":"api","replicas":1.5}`, `{"target":"api","replicas":"2"}`,
		`{"target":"api","replicas":18446744073709551616}`, `{"target":"api","scope":"service"}`,
	} {
		t.Run(raw, func(t *testing.T) {
			_, err := routingEvalOperationIntent(llm.ToolCall{Name: "service_replicas_set", Arguments: raw})
			require.Error(t, err)
		})
	}
	intent, err := routingEvalOperationIntent(llm.ToolCall{Name: "service_replicas_set", Arguments: `{"target":"api","replicas":9007199254740993}`})
	require.NoError(t, err)
	require.NotNil(t, intent.Replicas)
	assert.Equal(t, uint64(9007199254740993), *intent.Replicas)
}

func newRoutingEvalRegressionService(t *testing.T, model llm.Completer, executor ToolExecutor, history conversation.HistoryStorage) *Service {
	t.Helper()
	service, err := NewService(t.Context(), Config{
		Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, ModelName: "test", MaxTokens: 1200,
		RoutingEvalSingleLoop: true, ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
	}, serviceStore(t, []servicemodel.Info{{Stack: "routing-eval-main", Name: "routing-eval-api"}}),
		newRAGRepository(t), model, llm.NewMockEmbedder(gomock.NewController(t)), executor, &dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	require.NoError(t, err)
	return service
}

func TestRoutingEvalServiceRepairsArgumentsThenCollectsAndConfirmsWithoutModels(t *testing.T) {
	ctrl := gomock.NewController(t)
	model := llm.NewMockCompleter(ctrl)
	executor := NewMockToolExecutor(ctrl)
	executor.EXPECT().Definitions().Return([]routing.ToolDefinition{{Name: "service_replicas_set", Writable: true, Terminal: true}}).AnyTimes()
	gomock.InOrder(
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{ToolCalls: []llm.ToolCall{{Name: "tools_load", Arguments: `{"names":["service_replicas_set"]}`}}}, nil),
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{ToolCalls: []llm.ToolCall{{Name: "service_replicas_set", Arguments: `{"stack_name":"routing-eval-api"}`}}}, nil),
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req llm.CompletionRequest) (llm.CompletionResponse, error) {
			assert.Contains(t, req.Messages[len(req.Messages)-1].Content, "unexpected argument")
			// The model invents a count even though the user did not supply it.
			return llm.CompletionResponse{ToolCalls: []llm.ToolCall{{Name: "service_replicas_set", Arguments: `{"target":"routing-eval-api","replicas":3}`}}}, nil
		}),
	)
	executor.EXPECT().Execute(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req routing.Request) (string, error) {
		assert.JSONEq(t, `{"stack":"routing-eval-main","service":"routing-eval-api","replicas":2}`, req.Payload.(string))
		return `{"stack":"routing-eval-main","service":"routing-eval-api","replicas":2}`, nil
	})
	history := newSQLHistory(t)
	service := newRoutingEvalRegressionService(t, model, executor, history)
	first := service.Chat(t.Context(), ChatRequest{ConversationID: "mutation", Message: "Scale routing-eval-api"})
	require.Equal(t, StatusCompleted, first.Status)
	assert.Contains(t, first.Answer, "How many replicas")
	pending, ok := service.graph.operations.pending.get("mutation")
	require.True(t, ok)
	assert.Equal(t, "routing-eval-api", pending.Service)
	second := service.Chat(t.Context(), ChatRequest{ConversationID: "mutation", Message: "2"})
	require.NotNil(t, second.Selection)
	third := service.Chat(t.Context(), ChatRequest{ConversationID: "mutation", Message: "yes"})
	require.Equal(t, StatusCompleted, third.Status)
	assert.Contains(t, third.Answer, "updated successfully")
	_, ok = service.graph.operations.pending.get("mutation")
	assert.False(t, ok)
}

func TestRoutingEvalPendingAcceptsUnqualifiedHyphenatedTarget(t *testing.T) {
	ctrl := gomock.NewController(t)
	model := llm.NewMockCompleter(ctrl) // No completion is allowed for this clarification.
	executor := NewMockToolExecutor(ctrl)
	service := newRoutingEvalRegressionService(t, model, executor, newSQLHistory(t))
	service.graph.operations.pending.set("target", PendingOperation{Type: router.OperationServiceReplicasSet, Stage: PendingOperationCollecting, Replicas: uint64Pointer(2)})
	response := service.Chat(t.Context(), ChatRequest{ConversationID: "target", Message: "routing-eval-api"})
	require.Equal(t, StatusCompleted, response.Status)
	require.NotNil(t, response.Selection)
	pending, ok := service.graph.operations.pending.get("target")
	require.True(t, ok)
	assert.Equal(t, PendingOperationConfirmation, pending.Stage)
	assert.Equal(t, "routing-eval-main", pending.Stack)
}

func TestRoutingEvalPendingCollectionCanBeCancelledWithoutModels(t *testing.T) {
	for _, message := range []string{"no", "нет", "cancel", "отмена", "отменить"} {
		t.Run(message, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			model := llm.NewMockCompleter(ctrl)
			executor := NewMockToolExecutor(ctrl)
			service := newRoutingEvalRegressionService(t, model, executor, newSQLHistory(t))
			service.graph.operations.pending.set("cancel", PendingOperation{
				Type: router.OperationServiceReplicasSet, Stage: PendingOperationCollecting,
				Stack: "routing-eval-main", Service: "routing-eval-api",
			})
			response := service.Chat(t.Context(), ChatRequest{ConversationID: "cancel", Message: message})
			require.Equal(t, StatusCompleted, response.Status)
			assert.Equal(t, "Operation cancelled.", response.Answer)
			_, pending := service.graph.operations.pending.get("cancel")
			assert.False(t, pending)
		})
	}
}

func TestRoutingEvalPostmortemUsesCurrentTurnAndPersistsEvidence(t *testing.T) {
	ctrl := gomock.NewController(t)
	model := llm.NewMockCompleter(ctrl)
	generator := postmortem.NewMockGenerator(ctrl)
	executor := NewMockToolExecutor(ctrl)
	db := testutil.OpenSQLite(t)
	history := conversation.NewSQLHistoryStorage(db)
	pm := postmortem.NewService(assistantrepository.NewPostmortemRepository(db), history, generator, db, "Postmortem created.")
	pmTool := tools.NewPostmortemGenerate(pm)
	executor.EXPECT().Definitions().Return([]routing.ToolDefinition{
		{Name: "alert_get", IncidentInvestigation: true, ParametersJSONSchema: map[string]any{"type": "object"}}, pmTool.Definition(),
	}).AnyTimes()
	gomock.InOrder(
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{ToolCalls: []llm.ToolCall{{Name: "alert_get", Arguments: `{"id":"alert-real"}`}}}, nil),
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{ToolCalls: []llm.ToolCall{{Name: "postmortem_generate", Arguments: `{}`}}}, nil),
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{ToolCalls: []llm.ToolCall{{Name: "tools_load", Arguments: `{"names":["postmortem_generate"]}`}}}, nil),
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{ToolCalls: []llm.ToolCall{{Name: "postmortem_generate", Arguments: `{}`}}}, nil),
	)
	executor.EXPECT().Execute(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, req routing.Request) (string, error) {
		if req.ToolName == "alert_get" {
			return `{"alert":{"id":"alert-real","kind":"service_drift"}}`, nil
		}
		response, err := pmTool.Execute(ctx, req)
		if err != nil {
			return "", err
		}
		encoded, err := json.Marshal(response.Payload)
		return string(encoded), err
	}).Times(2)
	generator.EXPECT().Generate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, evidence postmortem.Evidence) (postmortem.Generated, conversation.TokenUsage, error) {
		require.Contains(t, evidence.KnownIdentifiers.AlertIDs, "alert-real")
		require.Len(t, evidence.Messages, 2)
		assert.Nil(t, evidence.Messages[1].Timestamp)
		assert.Contains(t, evidence.Messages[1].ToolCalls[0].Result, "service_drift")
		return postmortem.Generated{Title: "Drift", Summary: "Known drift", Markdown: "# Drift"}, conversation.TokenUsage{InputTokens: 10}, nil
	})
	service := newRoutingEvalRegressionService(t, model, executor, history)
	response := service.Chat(t.Context(), ChatRequest{ConversationID: "incident", Message: "Create postmortem for alert-real"})
	require.Equal(t, StatusCompleted, response.Status)
	require.Len(t, response.Artifacts, 1)
	saved, found, err := history.ReadChat(t.Context(), "incident")
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, saved.Turns, 2)
	require.Len(t, saved.Turns[1].ToolCalls, 3)
	assert.True(t, saved.IncidentInvestigation)
	cached, ok := service.conversationStorage.Get("incident")
	require.True(t, ok)
	assert.Equal(t, saved.Turns[1].ToolCalls, cached.Turns[1].ToolCalls)
}

func TestRoutingEvalEvidenceAndRepeatSignature(t *testing.T) {
	message := routingEvalMessageForModel(conversation.Turn{Role: "assistant", Content: "Checked", ToolCalls: []conversation.ToolCall{{Name: "service_health_get", Arguments: `{"stack_name":"main","service_name":"api","private":"omit-me"}`, Result: `{"status":"healthy"}`}}})
	assert.Contains(t, message.Content, `"stack_name":"main"`)
	assert.NotContains(t, message.Content, "omit-me")
	assert.Equal(t, routingEvalToolBatchSignature([]llm.ToolCall{{Name: "read", Arguments: `{"a":1,"b":2}`}}), routingEvalToolBatchSignature([]llm.ToolCall{{Name: "read", Arguments: `{ "b": 2, "a": 1 }`}}))
	assert.Len(t, routingEvalRecentHistory(make([]conversation.Turn, 12)), 8)
}

func TestRoutingEvalBudgetSurvivesCompleterRestart(t *testing.T) {
	ctrl := gomock.NewController(t)
	model := llm.NewMockCompleter(ctrl)
	model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{Usage: llm.Usage{InputTokens: 100, OutputTokens: 10}}, nil).Times(2)
	dir := t.TempDir()
	req := llm.CompletionRequest{MaxTokens: 100}
	_, err := newRoutingEvalCompleter(model, dir).Complete(t.Context(), req)
	require.NoError(t, err)
	_, err = newRoutingEvalCompleter(model, dir).Complete(t.Context(), req)
	require.NoError(t, err)
	budget, err := readRoutingEvalBudget(filepath.Join(dir, routingEvalBudgetFileName))
	require.NoError(t, err)
	assert.Equal(t, 2, budget.Calls)
	assert.EqualValues(t, 200, budget.InputTokens)
	budget.Calls = routingEvalCallBudget
	require.NoError(t, budget.save(filepath.Join(dir, routingEvalBudgetFileName)))
	_, err = newRoutingEvalCompleter(model, dir).Complete(t.Context(), req)
	require.ErrorContains(t, err, "budget exhausted")
}

func TestRoutingEvalBudgetRejectsOversizeRequest(t *testing.T) {
	_, _, err := (routingEvalBudget{InputTokens: routingEvalInputBudget - 100}).reserve(llm.CompletionRequest{MaxTokens: 1})
	require.ErrorContains(t, err, "budget exhausted")
}

func TestRoutingEvalReplicaCountMustAppearAsUserValue(t *testing.T) {
	for _, tc := range []struct {
		message string
		count   uint64
		valid   bool
	}{
		{"Измени число реплик routing-eval-api", 3, false},
		{"Scale api3", 3, false},
		{"Scale api to 2", 3, false},
		{"Scale api to 2", 2, true},
		{"Измени число реплик на 2.", 2, true},
		{"Scale api to -2", 2, false},
		{"Scale api to 1.5", 1, false},
	} {
		t.Run(tc.message, func(t *testing.T) {
			assert.Equal(t, tc.valid, routingEvalReplicaCountInMessage(tc.message, tc.count))
		})
	}
}

func TestRoutingEvalMalformedArgumentsAreNotReplayedToProvider(t *testing.T) {
	calls := []llm.ToolCall{{ID: "bad", Name: "alert_list", Arguments: `{"status":"open"},{"name":"tools_load"}`}}
	history := toolCallsForModelHistory(calls)
	assert.Equal(t, "bad", history[0].ID)
	assert.Equal(t, "alert_list", history[0].Name)
	assert.JSONEq(t, `{}`, history[0].Arguments)
	assert.Contains(t, calls[0].Arguments, "tools_load", "execution must still reject the original malformed arguments")
}

func TestRoutingEvalDollarBudgetRejectsBeforeTokenLimits(t *testing.T) {
	budget := routingEvalBudget{InputTokens: 100_000_000, OutputTokens: 16_500_000}
	_, _, err := budget.reserve(llm.CompletionRequest{MaxTokens: 200_000})
	require.ErrorContains(t, err, "budget exhausted")
}
