package handlers

import (
	"encoding/json/v2"
	"net/http"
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

func TestAssistantUsage(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	history := assistantrepository.NewConversationHistoryRepository(db)
	now := time.Now().UTC()
	_, err = history.SaveTurns(ctx, "first-chat", assistantdomain.SaveOptions{}, assistantdomain.TokenUsage{InputTokens: 12, OutputTokens: 3, TotalTokens: 16})
	require.NoError(t, err)
	_, err = history.SaveTurns(ctx, "second-chat", assistantdomain.SaveOptions{}, assistantdomain.TokenUsage{InputTokens: 6, OutputTokens: 2, TotalTokens: 8})
	require.NoError(t, err)
	completer := newTestModelCompleter(t)
	service := assistantchat.NewService(assistantchat.Config{
		Localizer: newTestAssistantTexts(t, "en"),
		Enabled:   true, ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
	}, assistantrepository.NewInMemoryConversationStorage(time.Hour, assistantchat.MaxConversationTurns),
		servicestore.NewSQLStore(db), completer, nil,
		dispatcher.NewOutboxDispatcher(outbox.New(db)), &metrics.NopAssistant{})
	h := newTestAssistantHandler(service, newTestAssistantTexts(t, "en"))

	for _, tc := range []struct {
		name     string
		from, to time.Time
		interval generated.AssistantUsageInterval
	}{
		{"recorded usage", now.AddDate(0, 0, -1), now.AddDate(0, 0, 2), "daily"},
		{"no usage", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2020, 2, 1, 0, 0, 0, 0, time.UTC), "monthly"},
		{"inverted dates", now, now.AddDate(0, 0, -1), "weekly"},
		{"equal dates", now, now, "weekly"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err := h.GetAssistantUsage(t.Context(), generated.GetAssistantUsageParams{From: tc.from, To: tc.to, Interval: tc.interval})
			if tc.name == "inverted dates" || tc.name == "equal dates" {
				assertHTTPStatusError(t, err, http.StatusBadRequest)
				return
			}
			require.NoError(t, err)
			encoded, err := json.Marshal(response)
			require.NoError(t, err)
			if tc.name == "no usage" {
				assert.JSONEq(t, `{"buckets":[]}`, string(encoded))
			}
			if tc.name == "recorded usage" {
				var payload struct {
					Buckets []struct {
						Start  string `json:"start"`
						Input  int64  `json:"input_tokens"`
						Output int64  `json:"output_tokens"`
						Total  int64  `json:"total_tokens"`
					} `json:"buckets"`
				}
				require.NoError(t, json.Unmarshal(encoded, &payload))
				require.NotEmpty(t, payload.Buckets)
				var total assistantdomain.TokenUsage
				for _, bucket := range payload.Buckets {
					_, err := time.Parse(time.DateOnly, bucket.Start)
					require.NoError(t, err)
					total.Add(assistantdomain.TokenUsage{InputTokens: bucket.Input, OutputTokens: bucket.Output, TotalTokens: bucket.Total})
				}
				assert.Equal(t, assistantdomain.TokenUsage{InputTokens: 18, OutputTokens: 5, TotalTokens: 24}, total)
			}
		})
	}
}
