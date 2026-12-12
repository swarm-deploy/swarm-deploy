package handlers

import (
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
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func TestAssistantArtifactsHTTPReturnsCompactUniversalCatalog(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	history := assistantrepository.NewConversationHistoryRepository(db)
	_, err = history.SaveTurns(ctx, "chat", assistantdomain.SaveOptions{}, assistantdomain.TokenUsage{},
		assistantdomain.Turn{Role: "user", Content: "private raw chat history"})
	require.NoError(t, err)
	_, err = history.UpdateTitle(ctx, "chat", "API investigation")
	require.NoError(t, err)
	at := time.Date(2026, 12, 2, 9, 10, 0, 0, time.UTC)
	for _, item := range []struct{ id, kind, label string }{
		{"postmortem-1", "postmortem", "API outage"},
		{"pull-1", "pull_request", "PR #42"},
		{"branch-1", "git_branch", "fix/api"},
		{"future-1", "future_type", "Future output"},
	} {
		_, err = db.Exec(ctx, `INSERT INTO assistant_artifacts (
			id, chat_id, turn_sequence, type, label, summary, search_text, url, payload, created_at, updated_at
		) VALUES (?, 'chat', 0, ?, ?, 'compact summary', 'private search text', '', '{"evidence":"private"}', ?, ?)`,
			item.id, item.kind, item.label, at, at)
		require.NoError(t, err)
	}

	repository := assistantrepository.NewArtifactRepository(db)
	completer := newTestModelCompleter(t)
	service := assistantchat.NewService(assistantchat.Config{
		Localizer: newTestAssistantTexts(t, "en"), Enabled: true,
		ConversationInMemoryTTL: time.Hour, ConversationHistory: history, Artifacts: repository,
	}, assistantrepository.NewInMemoryConversationStorage(time.Hour, assistantchat.MaxConversationTurns),
		servicestore.NewSQLStore(db), completer, nil,
		dispatcher.NewOutboxDispatcher(outbox.New(db)), &metrics.NopAssistant{})
	h := &handler{assistant: service, assistantTexts: newTestAssistantTexts(t, "en")}
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)

	request := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
		return response
	}
	response := request("/api/v1/assistant/artifacts?limit=10")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.NotContains(t, response.Body.String(), "payload")
	assert.NotContains(t, response.Body.String(), "search_text")
	assert.NotContains(t, response.Body.String(), "private raw chat history")
	assert.NotContains(t, response.Body.String(), "private search text")
	assert.NotContains(t, response.Body.String(), "evidence")

	var body generated.AssistantArtifactsResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Len(t, body.Artifacts, 4)
	assert.ElementsMatch(t, []string{"postmortem", "pull_request", "git_branch", "future_type"}, []string{
		body.Artifacts[0].Type, body.Artifacts[1].Type, body.Artifacts[2].Type, body.Artifacts[3].Type,
	})
	for _, item := range body.Artifacts {
		assert.Equal(t, "chat", item.SourceChatID)
		assert.Equal(t, "API investigation", item.SourceChatTitle)
		assert.Equal(t, "compact summary", item.Summary)
	}

	invalid := request("/api/v1/assistant/artifacts?cursor=" + strings.Repeat("x", 5))
	assert.Equal(t, http.StatusBadRequest, invalid.Code, invalid.Body.String())
}
