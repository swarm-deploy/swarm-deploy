package handlers

import (
	"encoding/json/v2"
	"mime"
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
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/postmortem"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func TestAssistantChatReadHTTP(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	history := assistantrepository.NewConversationHistoryRepository(db)
	reply := assistantdomain.Turn{Role: "assistant", Content: "Reply",
		Navigation: []assistantdomain.Navigation{{Type: "cron_history", Service: "nightly"}},
		Artifacts: []assistantdomain.Artifact{{
			Type: assistantdomain.ArtifactTypePullRequest, Label: "PR #42", URL: "https://example.com/pull/42",
		}}}
	_, err = history.SaveTurns(ctx, "chat", assistantdomain.SaveOptions{ReadOnly: true}, assistantdomain.TokenUsage{}, reply)
	require.NoError(t, err)
	persisted, found, err := history.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, persisted.Turns, 1)
	require.NoError(t, history.MarkIncidentInvestigation(ctx, "chat"))
	completer := newTestModelCompleter(t)
	service := assistantchat.NewService(assistantchat.Config{
		Localizer: newTestAssistantTexts(t, "en"),
		Enabled:   true, ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
	}, assistantrepository.NewInMemoryConversationStorage(time.Hour, assistantchat.MaxConversationTurns),
		servicestore.NewSQLStore(db), completer, nil,
		dispatcher.NewOutboxDispatcher(outbox.New(db)), &metrics.NopAssistant{})
	server := newTestAssistantServer(t, service, newTestAssistantTexts(t, "en"))

	const chatsPath = "/api/v1/assistant/chats"
	request := func(method, path, body string, status int) []byte {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		server.ServeHTTP(res, req)
		require.Equal(t, status, res.Code, res.Body.String())
		return res.Body.Bytes()
	}
	readUnread := func(want bool) {
		t.Helper()
		var list generated.AssistantChatsResponse
		require.NoError(t, json.Unmarshal(request(http.MethodGet, chatsPath, "", http.StatusOK), &list))
		require.Len(t, list.Chats, 1)
		assert.Equal(t, want, list.Chats[0].Unread)
		assert.True(t, list.Chats[0].ReadOnly)
		assert.True(t, list.Chats[0].IncidentInvestigation)
		primary, ok := list.Chats[0].PrimaryArtifact.Get()
		require.True(t, ok)
		assert.Equal(t, "PR #42", primary.Label)
	}

	var chat generated.AssistantChatHistory
	require.NoError(t, json.Unmarshal(request(http.MethodGet, chatsPath+"/chat", "", http.StatusOK), &chat))
	require.Len(t, chat.Messages, 1)
	assert.Zero(t, chat.Messages[0].Sequence)
	createdAt, ok := chat.Messages[0].CreatedAt.Get()
	require.True(t, ok)
	assert.Equal(t, persisted.Turns[0].CreatedAt.Truncate(time.Second), createdAt)
	require.Len(t, chat.Messages[0].Navigation, 1)
	nav := chat.Messages[0].Navigation[0]
	assert.Equal(t, "Run history", nav.Label)
	assert.Equal(t, "/realtime?cronHistory=1&service=nightly", nav.URL)
	assert.False(t, nav.RunID.IsSet())
	assert.False(t, nav.Stack.IsSet())
	require.Len(t, chat.Messages[0].Artifacts, 1)
	assert.Equal(t, "PR #42", chat.Messages[0].Artifacts[0].Label)
	assert.True(t, chat.Unread)
	assert.True(t, chat.ReadOnly)
	assert.True(t, chat.IncidentInvestigation)
	readUnread(true)

	request(http.MethodPut, chatsPath+"/chat/read", `{}`, http.StatusBadRequest)
	request(http.MethodPut, chatsPath+"/chat/read", `{"sequence":-1}`, http.StatusBadRequest)
	readUnread(true)

	request(http.MethodPut, chatsPath+"/chat/read", `{"sequence":0}`, http.StatusNoContent)
	readUnread(false)
	require.NoError(t, history.Append(ctx, "chat", reply))
	request(http.MethodPut, chatsPath+"/chat/read", `{"sequence":0}`, http.StatusNoContent)
	readUnread(true)
}

func TestExportAssistantChatMarkdownHTTP(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	history := assistantrepository.NewConversationHistoryRepository(db)
	const id = "abcdef12-3456"
	_, err = history.SaveTurns(ctx, id, assistantdomain.SaveOptions{ReadOnly: true}, assistantdomain.TokenUsage{},
		assistantdomain.Turn{Role: "user", Content: "Question"},
		assistantdomain.Turn{
			Role: "assistant", Content: "**Ответ**", Activity: []string{"superseded trace"},
			ToolCalls: []assistantdomain.ToolCall{{
				Name: "alert_list", Arguments: `{"scope":"argument marker"}`, Result: "result marker",
			}},
		})
	require.NoError(t, err)
	localizer := newTestAssistantTexts(t, "en")
	renderer, err := assistantchat.NewMarkdownRenderer(localizer.Text, time.UTC, weblinks.NewRouter("https://example.com", "/app"))
	require.NoError(t, err)
	service := assistantchat.NewService(assistantchat.Config{
		Localizer: localizer, Enabled: true, ConversationHistory: history, MarkdownRenderer: renderer,
	}, assistantrepository.NewInMemoryConversationStorage(time.Hour, assistantchat.MaxConversationTurns),
		servicestore.NewSQLStore(db), newTestModelCompleter(t), nil,
		dispatcher.NewOutboxDispatcher(outbox.New(db)), &metrics.NopAssistant{})
	server := newTestAssistantServer(t, service, localizer)

	download := func(chatID string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/assistant/chats/"+chatID+"/export.md", nil)
		res := httptest.NewRecorder()
		server.ServeHTTP(res, req)
		return res
	}
	res := download(id)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	assert.Equal(t, "text/markdown; charset=utf-8", res.Header().Get("Content-Type"))
	assert.Equal(t, "private, no-store", res.Header().Get("Cache-Control"))
	assert.Regexp(t, `^attachment; filename="chat-\d{4}-\d{2}-\d{2}-abcdef12\.md"$`, res.Header().Get("Content-Disposition"))
	body := res.Body.String()
	assert.Contains(t, body, "[Open chat in Swarm Deploy](https://example.com/app/overview?assistant="+id+")")
	assert.Contains(t, body, "**Ответ**")
	assert.Contains(t, body, "**Activity**")
	assert.Contains(t, body, "Searching alerts · Completed")
	assert.NotContains(t, body, "argument marker")
	assert.NotContains(t, body, "result marker")
	assert.NotContains(t, body, "superseded trace")
	assert.NotContains(t, body, "Total tokens")
	assert.NotContains(t, body, "**Artifacts**")
	assert.NotContains(t, body, "still responding")
	saved, found, err := history.ReadChat(ctx, id)
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, saved.Unread)
	missing := download("absent")
	assert.Equal(t, http.StatusNotFound, missing.Code)
	mediaType, _, err := mime.ParseMediaType(missing.Header().Get("Content-Type"))
	require.NoError(t, err)
	assert.Equal(t, "application/json", mediaType)
	assert.JSONEq(t, `{"error_code":"chat_not_found","error_message":"Assistant chat \"absent\" not found."}`, missing.Body.String())
}

func TestAssistantChatReadOmitsLegacyMessageCreatedAt(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	history := assistantrepository.NewConversationHistoryRepository(db)
	now := time.Now().UTC()
	require.NoError(t, history.Save(ctx, assistantdomain.Chat{
		ID: "legacy", Title: "Legacy", CreatedAt: now, UpdatedAt: now,
		Turns: []assistantdomain.Turn{{Role: "user", Content: "Before timestamps"}},
	}))
	completer := newTestModelCompleter(t)
	service := assistantchat.NewService(assistantchat.Config{
		Localizer: newTestAssistantTexts(t, "en"),
		Enabled:   true, ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
	}, assistantrepository.NewInMemoryConversationStorage(time.Hour, assistantchat.MaxConversationTurns),
		servicestore.NewSQLStore(db), completer, nil,
		dispatcher.NewOutboxDispatcher(outbox.New(db)), &metrics.NopAssistant{})
	server := newTestAssistantServer(t, service, newTestAssistantTexts(t, "en"))

	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/assistant/chats/legacy", nil)
	res := httptest.NewRecorder()
	server.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	assert.NotContains(t, res.Body.String(), "created_at\":null")

	var chat generated.AssistantChatHistory
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &chat))
	require.Len(t, chat.Messages, 1)
	assert.False(t, chat.Messages[0].CreatedAt.IsSet())
}

func TestAssistantChatRenameHTTP(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	history := assistantrepository.NewConversationHistoryRepository(db)
	artifact := assistantdomain.Artifact{
		Type: assistantdomain.ArtifactTypePullRequest, Label: "PR #42", URL: "https://example.com/pull/42",
	}
	_, err = history.SaveTurns(ctx, "chat", assistantdomain.SaveOptions{CreatedBy: "alice", ReadOnly: true},
		assistantdomain.TokenUsage{InputTokens: 7, OutputTokens: 3, TotalTokens: 10},
		assistantdomain.Turn{Role: "user", Content: "Original title"},
		assistantdomain.Turn{Role: "assistant", Content: "Reply", Artifacts: []assistantdomain.Artifact{artifact}})
	require.NoError(t, err)
	before, found, err := history.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)

	completer := newTestModelCompleter(t)
	service := assistantchat.NewService(assistantchat.Config{
		Localizer: newTestAssistantTexts(t, "en"),
		Enabled:   true, ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
	}, assistantrepository.NewInMemoryConversationStorage(time.Hour, assistantchat.MaxConversationTurns),
		servicestore.NewSQLStore(db), completer, nil,
		dispatcher.NewOutboxDispatcher(outbox.New(db)), &metrics.NopAssistant{})
	server := newTestAssistantServer(t, service, newTestAssistantTexts(t, "en"))

	request := func(path, body string, status int) []byte {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, http.MethodPut, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		server.ServeHTTP(res, req)
		require.Equal(t, status, res.Code, res.Body.String())
		return res.Body.Bytes()
	}

	var response generated.AssistantChatTitleResponse
	require.NoError(t, json.Unmarshal(request(
		"/api/v1/assistant/chats/chat/title",
		`{"title":"  Outbox  diagnostics  "}`,
		http.StatusOK,
	), &response))
	assert.Equal(t, "Outbox  diagnostics", response.Title)

	after, found, err := history.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	want := before
	want.Title = "Outbox  diagnostics"
	assert.Equal(t, want, after)
	assert.Equal(t, before.UpdatedAt, after.UpdatedAt)
	summaries, err := history.ReadChats(ctx)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, "Outbox  diagnostics", summaries[0].Title)
	assert.Equal(t, before.UpdatedAt, summaries[0].UpdatedAt)

	request("/api/v1/assistant/chats/chat/title", `{}`, http.StatusBadRequest)
	request("/api/v1/assistant/chats/chat/title", `{"title":""}`, http.StatusBadRequest)
	request("/api/v1/assistant/chats/chat/title", `{"title":"   "}`, http.StatusBadRequest)
	tooLong, err := json.Marshal(map[string]string{"title": strings.Repeat("я", 61)})
	require.NoError(t, err)
	request("/api/v1/assistant/chats/chat/title", string(tooLong), http.StatusBadRequest)
	request("/api/v1/assistant/chats/missing/title", `{"title":"Title"}`, http.StatusNotFound)

	_, err = db.Exec(ctx, "CREATE TRIGGER reject_chat_title BEFORE UPDATE OF title ON assistant_chats "+
		"BEGIN SELECT RAISE(ABORT, 'sensitive storage error'); END")
	require.NoError(t, err)
	body := request("/api/v1/assistant/chats/chat/title", `{"title":"Another title"}`, http.StatusInternalServerError)
	assert.Contains(t, string(body), "Could not rename the assistant chat")
	assert.NotContains(t, string(body), "sensitive storage error")
}

func TestAssistantLocalizedReadFailures(t *testing.T) {
	t.Parallel()
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	history := assistantrepository.NewConversationHistoryRepository(db)
	localizer := newTestAssistantTexts(t, "ru")
	service := assistantchat.NewService(assistantchat.Config{
		Localizer: localizer, Enabled: true, ConversationHistory: history,
		Postmortems: postmortem.NewService(assistantrepository.NewPostmortemRepository(db), history, nil, db, ""),
	}, assistantrepository.NewInMemoryConversationStorage(time.Hour, assistantchat.MaxConversationTurns),
		nil, newTestModelCompleter(t), nil, &dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	server := newTestAssistantServer(t, service, localizer)
	require.NoError(t, db.Close())

	for _, tc := range []struct{ path, message string }{
		{"/chats", "Не удалось загрузить список чатов ассистента"},
		{"/chats/one", "Не удалось загрузить чат ассистента"},
		{"/chats/one/export.md", "Не удалось загрузить чат ассистента"},
		{"/usage?from=2026-01-01&to=2026-02-01&interval=daily", "Не удалось загрузить данные о расходе токенов ассистента"},
		{"/postmortems/one", "Не удалось загрузить postmortem"},
		{"/postmortems", "Не удалось выполнить поиск postmortems"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant"+tc.path, nil))
			require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
			assert.JSONEq(t, `{"error_code":"internal_error","error_message":"`+tc.message+`"}`, rec.Body.String())
		})
	}
}
