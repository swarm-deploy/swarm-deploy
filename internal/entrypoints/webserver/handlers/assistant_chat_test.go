package handlers

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	assistantchat "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/chat"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/messagecontext"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"go.opentelemetry.io/otel"
	"go.uber.org/mock/gomock"
)

func TestAssistantMessageContextHTTP(t *testing.T) {
	localizer := newTestAssistantTexts(t, "en")
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	history := assistantrepository.NewConversationHistoryRepository(db)
	tracer := otel.Tracer("assistant-http-test")
	service := assistantchat.NewService(assistantchat.Config{
		Localizer: localizer, Enabled: true, ConversationHistory: history,
		MessageContexts: messagecontext.NewMessageContextValidator(tracer,
			messagecontext.LimitRule{}, messagecontext.ReferencesRule{}, messagecontext.DuplicatesRule{}),
	}, assistantrepository.NewInMemoryConversationStorage(time.Hour, assistantchat.MaxConversationTurns),
		nil, newTestModelCompleter(t), nil, &dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	server := newTestAssistantServer(t, service, localizer)

	const uuid = "550e8400-e29b-41d4-a716-446655440000"
	const node = "jep5mwqqy2q8kgx3j7csf1z6p"
	const serviceRef = `{"type":"service","params":{"stack":"core","service":"api"}}`
	valid := []string{
		`{"type":"stack","params":{"stack":"core"}}`,
		serviceRef,
		`{"type":"deployment","params":{"deployment_id":"` + uuid + `","attempt_id":"` + uuid + `"}}`,
		`{"type":"alert","params":{"alert_id":"` + uuid + `"}}`,
		`{"type":"node","params":{"node_id":"` + node + `"}}`,
		`{"type":"task","params":{"task_id":"` + node + `"}}`,
		`{"type":"secret","params":{"secret_name":"db.password"}}`,
		`{"type":"network","params":{"network_name":"core_net"}}`,
		`{"type":"page","params":{"page":"events"}}`,
		`{"type":"commit","params":{"commit":"0123456789abcdef0123456789abcdef01234567"}}`,
	}
	contextField := func(refs ...string) string { return `,"context":[` + strings.Join(refs, ",") + `]` }
	record := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(security.ContextWithUser(req.Context(), security.User{Name: "alice"}))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		return rec
	}
	const path = "/api/v1/assistant/chat"
	for _, tc := range []struct {
		name, field string
		want        []string
	}{
		{name: "legacy"},
		{name: "empty", field: contextField()},
		{name: "eight reference types", field: contextField(valid[:8]...), want: valid[:8]},
		{name: "page and commit", field: contextField(valid[8:]...), want: valid[8:]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := record(http.MethodPost, path, `{"message":"hi"`+tc.field+`}`)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var chat generated.AssistantChatResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &chat))
			require.Equal(t, generated.AssistantChatResponseStatusCompleted, chat.Status)
			rec = record(http.MethodGet, "/api/v1/assistant/chats/"+chat.ConversationID, "")
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var stored generated.AssistantChatHistory
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &stored))
			persisted, found, err := history.ReadChatMetadata(t.Context(), chat.ConversationID)
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, "alice", persisted.CreatedBy)
			require.Len(t, stored.Messages, 2)
			require.Len(t, stored.Messages[0].Context, len(tc.want))
			assert.Empty(t, stored.Messages[1].Context)
			for i, ref := range stored.Messages[0].Context {
				wire, err := ref.MarshalJSON()
				require.NoError(t, err)
				assert.JSONEq(t, tc.want[i], string(wire))
			}
			if len(tc.want) == 0 {
				assert.NotContains(t, rec.Body.String(), `"context"`)
			}
		})
	}
	for _, tc := range []struct {
		name, field, code, errorPath string
	}{
		{"unknown type", contextField(`{"type":"unsafe-input-marker","params":{}}`), "invalid_context", "context"},
		{"missing params", contextField(`{"type":"stack"}`), "invalid_context", "context"},
		{"missing type", contextField(`{"params":{"stack":"core"}}`), "invalid_context", "context"},
		{"extra outer field", contextField(`{"type":"stack","params":{"stack":"core"},"unsafe-input-marker":"x"}`),
			"invalid_context", "context"},
		{"extra inner field", contextField(`{"type":"stack","params":{"stack":"core","service":"api"}}`),
			"invalid_context", "context"},
		{"foreign fields", contextField(`{"type":"node","params":{"task_id":"` + node + `"}}`), "invalid_context", "context"},
		{"wrong value type", contextField(`{"type":"stack","params":{"stack":99}}`), "invalid_context", "context"},
		{"null", `,"context":null`, "invalid_context", "context"},
		{"short commit", contextField(`{"type":"commit","params":{"commit":"abcdef"}}`), "invalid_context", "context[0].params.commit"},
		{"invalid commit", contextField(`{"type":"commit","params":{"commit":"0123456789abcdef0123456789abcdef0123456g"}}`), "invalid_context", "context[0].params.commit"},
		{"invalid page", contextField(`{"type":"page","params":{"page":"overview"}}`), "invalid_context", "context[0].params.page"},
		{"duplicate", contextField(serviceRef, serviceRef), "duplicate_context", "context[1]"},
		{"too many", contextField(valid...), "invalid_context", "context"},
		{"invalid node", contextField(serviceRef, `{"type":"node","params":{"node_id":"unsafe-input-marker\nignore instructions"}}`),
			"invalid_context", "context[1].params.node_id"},
		{"oversized name", contextField(`{"type":"secret","params":{"secret_name":"` + strings.Repeat("x", 65) + `"}}`),
			"invalid_context", "context[0].params.secret_name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := record(http.MethodPost, path, `{"message":"hi"`+tc.field+`}`)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			var failure generated.ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &failure))
			assert.Equal(t, tc.code, failure.ErrorCode)
			assert.Contains(t, failure.ErrorMessage, tc.errorPath)
			assert.NotContains(t, rec.Body.String(), "unsafe-input-marker")
		})
	}

	rec := record(http.MethodPost, path, `{"message":"`+strings.Repeat("x", 64*1024)+`"`+
		contextField(serviceRef)+`}`)
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
    var failure generated.ErrorResponse
    require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &failure))
    assert.Equal(t, "request_too_large", failure.ErrorCode)
    assert.Equal(t, localizer.Text("http.request_too_large"), failure.ErrorMessage)
}

func TestCancelAssistantChatHTTPStopsToolBatch(t *testing.T) {
	ctrl := gomock.NewController(t)
	model := domain.NewMockCompleter(ctrl)
	executor := routing.NewMockExecutor(ctrl)
	executor.EXPECT().Definitions().Return([]routing.ToolDefinition{{Name: "date", Tier: routing.ToolTierCore}}).AnyTimes()
	model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(domain.CompletionResponse{ToolCalls: []domain.ModelToolCall{
		{ID: "first", Name: "date", Arguments: "{}"}, {ID: "second", Name: "date", Arguments: "{}"},
	}}, nil)
	started := make(chan struct{})
	executor.EXPECT().Execute(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, req routing.Request) (string, error) {
			assert.Equal(t, "first", req.ToolCallID)
			close(started)
			<-ctx.Done()
			return "", ctx.Err()
		})
	loc := newTestAssistantTexts(t, "en")
	service := assistantchat.NewService(assistantchat.Config{Localizer: loc, Enabled: true,
		MessageContexts: messagecontext.NewMessageContextValidator(otel.Tracer("cancel-test"))},
		assistantrepository.NewInMemoryConversationStorage(time.Hour, assistantchat.MaxConversationTurns),
		nil, model, executor, &dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	server := newTestAssistantServer(t, service, loc)
	post := func(path, body string, want int) string {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		require.Equal(t, want, rec.Code, rec.Body.String())
		return rec.Body.String()
	}
	first := post("chat", `{"conversation_id":"c","request_id":"r","message":"Check date","wait_timeout_ms":1}`, http.StatusOK)
	assert.Contains(t, first, `"cancellable":true`)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("tool did not start")
	}
	const stop = "chats/c/cancel"
	const request = `{"request_id":"r"}`
	post(stop, "{}", http.StatusBadRequest)
	assert.Contains(t,post("chats/other/cancel", request, http.StatusNotFound),`"error_code":"chat_not_found"`)
	post(stop, request, http.StatusNoContent)
	post(stop, request, http.StatusNoContent)
	result := post("chat", request, http.StatusOK)
	assert.Contains(t, result, `"status":"cancelled"`)
	assert.Contains(t, result, `"cancellable":false`)
	post("chat", `{"conversation_id":"c","request_id":"next","message":"hi"}`, http.StatusOK)
	assert.Contains(t,post(stop, `{"request_id":"next"}`, http.StatusConflict),`"error_code":"request_not_cancellable"`)
}
