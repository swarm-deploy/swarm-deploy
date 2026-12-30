package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/chat"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/messagecontext"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.opentelemetry.io/otel"
	"go.uber.org/mock/gomock"
)

type activityResponse struct {
	Activity []json.RawMessage `json:"activity"`
	Progress string            `json:"progress"`
}

type chatActivityResponse struct {
	activityResponse
	Status         domain.Status `json:"status"`
	ConversationID string        `json:"conversation_id"`
	RequestID      string        `json:"request_id"`
}

type historyActivityResponse struct {
	ActiveRequest *activityResponse  `json:"active_request"`
	Messages      []activityResponse `json:"messages"`
}

func activityChat(t *testing.T, h *handler, request *generated.AssistantChatRequest) chatActivityResponse {
	t.Helper()
	response, err := h.AssistantChat(t.Context(), request)
	require.NoError(t, err)
	payload, err := json.Marshal(response)
	require.NoError(t, err)
	var result chatActivityResponse
	require.NoError(t, json.Unmarshal(payload, &result))
	return result
}

func activityHistory(t *testing.T, h *handler, id string) historyActivityResponse {
	t.Helper()
	response, err := h.GetAssistantChat(t.Context(), generated.GetAssistantChatParams{ConversationID: id})
	require.NoError(t, err)
	payload, err := json.Marshal(response)
	require.NoError(t, err)
	var result historyActivityResponse
	require.NoError(t, json.Unmarshal(payload, &result))
	return result
}

func TestAssistantToolActivity(t *testing.T) {
	const (
		args       = `{"status":"open","limit":10,"details":{"enabled":false,"count":0,"missing":null,"list":[1,{"label":"x"},false,null]},"large":9007199254740993}`
		safeOutput = "tool-output-marker"
		safeError  = "tool-error-marker"
	)
	for _, cancel := range []bool{false, true} {
		name := "completed"
		if cancel {
			name = "cancelled"
		}
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			model := domain.NewMockCompleter(ctrl)
			executor := routing.NewMockExecutor(ctrl)
			executor.EXPECT().Definitions().Return([]routing.ToolDefinition{
				{Name: "date", Tier: routing.ToolTierCore, Description: "Date"},
				{Name: "alert_list", Tier: routing.ToolTierExtended, Category: "alerts", Description: "Alerts"},
			}).AnyTimes()
			alert := domain.ModelToolCall{ID: "duplicate-provider-id", Name: "alert_list", Arguments: args}
			call := func(calls ...domain.ModelToolCall) *gomock.Call {
				return model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(domain.CompletionResponse{ToolCalls: calls}, nil)
			}
			completions := []any{
				call(domain.ModelToolCall{ID: "date", Name: "date", Arguments: "{}"}),
				call(domain.ModelToolCall{ID: "load", Name: "tool_load", Arguments: `{"names":["alert_list"]}`}),
				call(alert, alert),
			}
			if !cancel {
				completions = append(completions, model.EXPECT().Complete(gomock.Any(), gomock.Any()).
					Return(domain.CompletionResponse{Content: "Checked the alerts."}, nil))
			}
			gomock.InOrder(completions...)

			entered := make(chan struct{})
			release := make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			request := routing.Request{ToolName: alert.Name, ToolCallID: alert.ID, Payload: args}
			gomock.InOrder(
				executor.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "date", ToolCallID: "date", Payload: "{}"}).
					Return(`{"marker":"`+safeOutput+`"}`, nil),
				executor.EXPECT().Execute(gomock.Any(), request).Return("", errors.New(safeError)),
				executor.EXPECT().Execute(gomock.Any(), request).DoAndReturn(func(ctx context.Context, _ routing.Request) (string, error) {
					close(entered)
					select {
					case <-ctx.Done():
						return "", ctx.Err()
					case <-release:
						return `{"marker":"` + safeOutput + `"}`, nil
					}
				}),
			)

			db := testutil.OpenSQLite(t)
			history := repository.NewConversationHistoryRepository(db)
			localizer, err := texts.New("ru")
			require.NoError(t, err)
			service := chat.NewService(chat.Config{
				Enabled: true, Localizer: localizer, ConversationHistory: history,
				MessageContexts: messagecontext.NewMessageContextValidator(otel.Tracer("assistant-test"), messagecontext.LimitRule{}),
			}, repository.NewInMemoryConversationStorage(time.Hour, chat.MaxConversationTurns),
				nil, model, executor, &dispatcher.NopDispatcher{}, metrics.NopAssistant{})
			h := newTestAssistantHandler(service, localizer)
			first := activityChat(t, h, &generated.AssistantChatRequest{Message: generated.NewOptString("Investigate open alerts"), WaitTimeoutMs: generated.NewOptInt32(1)})
			require.NotEmpty(t, first.ConversationID)
			require.NotEmpty(t, first.RequestID)
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("second alert call did not start")
			}
			poll := func(wait int32) chatActivityResponse {
				return activityChat(t, h, &generated.AssistantChatRequest{RequestID: generated.NewOptString(first.RequestID), WaitTimeoutMs: generated.NewOptInt32(wait)})
			}
			active := poll(1)
			require.Equal(t, domain.StatusInProgress, active.Status)
			require.Len(t, active.Activity, 3)
			assert.JSONEq(t, `{"id":"4","tool":"alert_list","title":"Поиск алертов","arguments":`+args+`,"status":"in_progress"}`, string(active.Activity[2]))
			assert.Contains(t, string(active.Activity[2]), "9007199254740993")
			assert.Contains(t, string(active.Activity[0]), `"arguments":{}`)
			assert.Contains(t, string(active.Activity[1]), `"status":"failed"`)
			during := activityHistory(t, h, first.ConversationID)
			require.NotNil(t, during.ActiveRequest)
			require.Len(t, during.ActiveRequest.Activity, len(active.Activity))
			for i, item := range during.ActiveRequest.Activity {
				assert.JSONEq(t, string(active.Activity[i]), string(item))
			}

			if cancel {
				require.NoError(t, service.CancelChat(first.ConversationID, first.RequestID))
			} else {
				close(release)
			}
			final := poll(5000)
			require.Equal(t, domain.Status(name), final.Status)
			assert.Empty(t, final.Progress)
			require.Len(t, final.Activity, 3)
			assert.JSONEq(t, string(active.Activity[0]), string(final.Activity[0]))
			assert.JSONEq(t, string(active.Activity[1]), string(final.Activity[1]))
			assert.Contains(t, string(final.Activity[2]), `"status":"`+name+`"`)
			assert.Contains(t, string(final.Activity[2]), `"duration_ms":`)
			var last struct {
				ID        string          `json:"id"`
				Arguments json.RawMessage `json:"arguments"`
			}
			require.NoError(t, json.Unmarshal(final.Activity[2], &last))
			assert.Equal(t, "4", last.ID)
			assert.JSONEq(t, args, string(last.Arguments))
			assert.Contains(t, string(last.Arguments), "9007199254740993")
			for _, item := range append(active.Activity, final.Activity...) {
				assert.NotContains(t, string(item), safeOutput)
				assert.NotContains(t, string(item), safeError)
			}

			reopened := activityHistory(t, h, first.ConversationID)
			assert.Nil(t, reopened.ActiveRequest)
			if cancel {
				require.Len(t, reopened.Messages, 1)
				return
			}
			require.Len(t, reopened.Messages, 2)
			require.Len(t, reopened.Messages[1].Activity, len(final.Activity))
			for i, item := range reopened.Messages[1].Activity {
				assert.JSONEq(t, string(final.Activity[i]), string(item))
			}
			var payload string
			require.NoError(t, db.Get(t.Context(), &payload,
				"SELECT payload FROM assistant_turns WHERE chat_id = ? AND sequence = ?", first.ConversationID, 1))
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(payload), &fields))
			assert.NotContains(t, fields, "activity")
			var calls []domain.ToolCall
			require.NoError(t, json.Unmarshal(fields["tool_calls"], &calls))
			require.Len(t, calls, 4)
			assert.Equal(t, "tool_load", calls[1].Name)
			assert.Equal(t, args, calls[3].Arguments)
			assert.NotEmpty(t, calls[3].Result)
		})
	}
}

func TestAssistantActivityReadsOldPayloadAndSerializesZeroDuration(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := repository.NewConversationHistoryRepository(db)
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	_, err := history.SaveTurns(t.Context(), "legacy", domain.SaveOptions{}, domain.TokenUsage{},
		domain.Turn{Role: "user", Content: "Check"},
		domain.Turn{Role: "assistant", Content: "Old text", Activity: []string{"Old progress"}},
		domain.Turn{Role: "assistant", Content: "Old tools", Activity: []string{"Old progress"}, ToolCalls: []domain.ToolCall{
			{Name: "custom_tool", Arguments: "{broken"},
			{Name: "tool_load", Error: "private loader failure"},
		}},
		domain.Turn{Role: "assistant", Content: "Instant", ToolCalls: []domain.ToolCall{
			{Name: "date", StartedAt: at, FinishedAt: at},
		}},
	)
	require.NoError(t, err)
	localizer, err := texts.New("en")
	require.NoError(t, err)
	service := chat.NewService(chat.Config{Enabled: true, Localizer: localizer, ConversationHistory: history},
		nil, nil, nil, nil, nil, nil)
	h := newTestAssistantHandler(service, localizer)
	reopened := activityHistory(t, h, "legacy")

	require.Len(t, reopened.Messages, 4)
	assert.Empty(t, reopened.Messages[1].Activity)
	require.Len(t, reopened.Messages[2].Activity, 2)
	assert.JSONEq(t, `{"id":"1","tool":"custom_tool","title":"custom_tool","arguments":{},"status":"completed"}`, string(reopened.Messages[2].Activity[0]))
	assert.JSONEq(t, `{"id":"2","tool":"tool_load","title":"Loading tool definitions","arguments":{},"status":"failed"}`, string(reopened.Messages[2].Activity[1]))
	require.Len(t, reopened.Messages[3].Activity, 1)
	assert.JSONEq(t, `{"id":"1","tool":"date","title":"Checking the current time","arguments":{},"status":"completed","duration_ms":0}`, string(reopened.Messages[3].Activity[0]))
}
