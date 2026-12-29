package handlers

import (
	"context"
	"mime"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	assistantchat "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/chat"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/postmortem"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestAssistantPostmortemsHTTP(t *testing.T) {
	db := testutil.OpenSQLite(t)
	ctx := t.Context()
	history := assistantrepository.NewConversationHistoryRepository(db)
	_, err := history.SaveTurns(ctx, "incident", assistantdomain.SaveOptions{}, assistantdomain.TokenUsage{},
		assistantdomain.Turn{Role: "user", Content: "Investigate the API outage"})
	require.NoError(t, err)

	repository := assistantrepository.NewPostmortemRepository(db)
	at := time.Date(2026, 12, 2, 9, 10, 0, 0, time.UTC)
	require.NoError(t, db.WithinTransaction(ctx, func(ctx context.Context) error {
		_, err := repository.Upsert(ctx, assistantdomain.Postmortem{
			ID: "postmortem-1", SourceChatID: "incident", Title: "API outage", Summary: "Requests failed",
			Resources: []assistantdomain.Resource{{Stack: "prod", Service: "api"}},
			Markdown:  "# API outage", CreatedAt: at, UpdatedAt: at,
		})
		return err
	}))

	localizer := newTestAssistantTexts(t, "en")
	service := assistantchat.NewService(assistantchat.Config{
		Localizer: localizer, Enabled: true, ConversationHistory: history,
		Postmortems: postmortem.NewService(repository, history, nil, db, ""),
	}, assistantrepository.NewInMemoryConversationStorage(time.Hour, assistantchat.MaxConversationTurns),
		nil, newTestModelCompleter(t), nil, &dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	server := newTestAssistantServer(t, service, localizer)

	for _, tc := range []struct {
		method, path string
		status       int
		contains     string
		omits        string
		code         string
	}{
		{http.MethodGet, "/postmortems/postmortem-1", http.StatusOK, `"markdown":"# API outage"`, "", ""},
		{http.MethodGet, "/postmortems?stack=prod&service=api", http.StatusOK, `"id":"postmortem-1"`, `"markdown"`, ""},
		{http.MethodGet, "/postmortems/absent", http.StatusNotFound, `Postmortem \"absent\" not found.`, "", "postmortem_not_found"},
		{http.MethodPost, "/chats/absent/postmortem", http.StatusNotFound, `Assistant chat \"absent\" not found.`, "", "chat_not_found"},
		{http.MethodPost, "/chats/incident/postmortem", http.StatusConflict, "A postmortem can only be generated", "", "incident_investigation_required"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tc.method, "/api/v1/assistant"+tc.path, nil))
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			mediaType, _, err := mime.ParseMediaType(rec.Header().Get("Content-Type"))
			require.NoError(t, err)
			assert.Equal(t, "application/json", mediaType)
			assert.Contains(t, rec.Body.String(), tc.contains)
			if tc.code != "" {
				assert.Contains(t, rec.Body.String(), `"error_code":"`+tc.code+`"`)
			}
			if tc.omits != "" {
				assert.NotContains(t, rec.Body.String(), tc.omits)
			}
		})
	}
}
