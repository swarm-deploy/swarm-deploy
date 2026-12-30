package handlers

import (
	"bytes"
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
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/postmortem"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"go.uber.org/mock/gomock"
)

func TestAssistantChatRead(t *testing.T) {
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
	h := newTestAssistantHandler(service, newTestAssistantTexts(t, "en"))

	readUnread := func(want bool) {
		t.Helper()
		result, err := h.ListAssistantChats(ctx)
		require.NoError(t, err)
		list := result.(*generated.AssistantChatsResponse)
		require.Len(t, list.Chats, 1)
		assert.Equal(t, want, list.Chats[0].Unread)
		assert.True(t, list.Chats[0].ReadOnly)
		assert.True(t, list.Chats[0].IncidentInvestigation)
		primary, ok := list.Chats[0].PrimaryArtifact.Get()
		require.True(t, ok)
		assert.Equal(t, "PR #42", primary.Label)
	}

	result, err := h.GetAssistantChat(ctx, generated.GetAssistantChatParams{ConversationID: "chat"})
	require.NoError(t, err)
	var chat generated.AssistantChatHistory
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &chat))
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

	markRead := func() {
		t.Helper()
		_, err := h.MarkAssistantChatRead(ctx, &generated.AssistantChatReadRequest{Sequence: 0}, generated.MarkAssistantChatReadParams{ConversationID: "chat"})
		require.NoError(t, err)
	}
	markRead()
	readUnread(false)
	require.NoError(t, history.Append(ctx, "chat", reply))
	markRead()
	readUnread(true)
}

func TestExportAssistantChatMarkdown(t *testing.T) {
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
	h := newTestAssistantHandler(service, localizer)

	headers := make(http.Header)
	var data bytes.Buffer
	writer := NewMockResponseWriter(gomock.NewController(t))
	writer.EXPECT().Header().Return(headers).AnyTimes()
	writer.EXPECT().Write(gomock.Any()).DoAndReturn(data.Write)
	require.NoError(t, h.ExportAssistantChatMarkdown(ctx, generated.ExportAssistantChatMarkdownParams{ConversationID: id}, writer))
	assert.Equal(t, "text/markdown; charset=utf-8", headers.Get("Content-Type"))
	assert.Equal(t, "private, no-store", headers.Get("Cache-Control"))
	assert.Regexp(t, `^attachment; filename="chat-\d{4}-\d{2}-\d{2}-abcdef12\.md"$`, headers.Get("Content-Disposition"))
	body := data.String()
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
	err = h.ExportAssistantChatMarkdown(ctx, generated.ExportAssistantChatMarkdownParams{ConversationID: "absent"}, writer)
	assertHTTPStatusError(t, err, http.StatusNotFound)
	assert.Equal(t, generated.ErrorResponse{ErrorCode: "chat_not_found", ErrorMessage: `Assistant chat "absent" not found.`}, h.NewError(ctx, err).Response)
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
	h := newTestAssistantHandler(service, newTestAssistantTexts(t, "en"))

	response, err := h.GetAssistantChat(ctx, generated.GetAssistantChatParams{ConversationID: "legacy"})
	require.NoError(t, err)
	encoded, err := json.Marshal(response)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), `"created_at":null`)
	chat := response.(*generated.AssistantChatHistory)
	require.Len(t, chat.Messages, 1)
	assert.False(t, chat.Messages[0].CreatedAt.IsSet())
}

func TestAssistantChatRename(t *testing.T) {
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
	h := newTestAssistantHandler(service, newTestAssistantTexts(t, "en"))

	rename := func(id, title string) (generated.RenameAssistantChatRes, error) {
		return h.RenameAssistantChat(ctx, &generated.AssistantChatTitleRequest{Title: title}, generated.RenameAssistantChatParams{ConversationID: id})
	}
	result, err := rename("chat", "  Outbox  diagnostics  ")
	require.NoError(t, err)
	response := result.(*generated.AssistantChatTitleResponse)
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

	for _, title := range []string{"", "   ", strings.Repeat("я", 61)} {
		_, err = rename("chat", title)
		assertHTTPStatusError(t, err, http.StatusBadRequest)
	}
	_, err = rename("missing", "Title")
	assertHTTPStatusError(t, err, http.StatusNotFound)
	_, err = db.Exec(ctx, "CREATE TRIGGER reject_chat_title BEFORE UPDATE OF title ON assistant_chats "+
		"BEGIN SELECT RAISE(ABORT, 'sensitive storage error'); END")
	require.NoError(t, err)
	_, err = rename("chat", "Another title")
	assertHTTPStatusError(t, err, http.StatusInternalServerError)
	body := h.NewError(ctx, err).Response.ErrorMessage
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
