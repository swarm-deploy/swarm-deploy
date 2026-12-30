package handlers

import (
	"context"
	"encoding/json/v2"
	"net/http"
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
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestAssistantPostmortems(t *testing.T) {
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
	h := newTestAssistantHandler(service, localizer)

	detail, err := h.GetAssistantPostmortem(t.Context(), generated.GetAssistantPostmortemParams{PostmortemID: "postmortem-1"})
	require.NoError(t, err)
	assert.Equal(t, "# API outage", detail.(*generated.AssistantPostmortem).Markdown)
	list, err := h.SearchAssistantPostmortems(t.Context(), generated.SearchAssistantPostmortemsParams{Stack: generated.NewOptString("prod"), Service: generated.NewOptString("api")})
	require.NoError(t, err)
	encoded, err := json.Marshal(list)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"id":"postmortem-1"`)
	assert.NotContains(t, string(encoded), `"markdown"`)
	_, err = h.GetAssistantPostmortem(t.Context(), generated.GetAssistantPostmortemParams{PostmortemID: "absent"})
	assertHTTPStatusError(t, err, http.StatusNotFound)
	failure := h.NewError(t.Context(), err).Response
	assert.Equal(t, "postmortem_not_found", failure.ErrorCode)
	assert.Contains(t, failure.ErrorMessage, `Postmortem "absent" not found.`)
	for _, tc := range []struct {
		id            string
		status        int
		code, message string
	}{
		{"absent", http.StatusNotFound, "chat_not_found", `Assistant chat "absent" not found.`},
		{"incident", http.StatusConflict, "incident_investigation_required", "A postmortem can only be generated"},
	} {
		_, err = h.GenerateAssistantPostmortem(t.Context(), generated.GenerateAssistantPostmortemParams{ConversationID: tc.id})
		assertHTTPStatusError(t, err, tc.status)
		failure = h.NewError(t.Context(), err).Response
		assert.Equal(t, tc.code, failure.ErrorCode)
		assert.Contains(t, failure.ErrorMessage, tc.message)
	}
}
