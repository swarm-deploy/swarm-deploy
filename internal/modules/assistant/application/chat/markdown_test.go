package chat

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
)

func TestChatMarkdown(t *testing.T) {
	at := time.Date(2026, 12, 14, 21, 30, 0, 0, time.UTC)
	history := domain.ChatHistory{
		ID: "chat-42", Title: "Бэкап", CreatedAt: at, UpdatedAt: at,
		Usage: &domain.TokenUsage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15},
		Messages: []domain.ChatMessage{
			{Role: "user", Content: "Запусти бэкап [пример](/example)"},
			{Role: "assistant", CreatedAt: at, Content: "**prod**\n\n```go\n{{ .Title }}\n[code](/example)\n```\n[history](/realtime?cronHistory=1&stack=prod)",
				Selection:      &domain.Selection{Options: []domain.SelectionOption{{Label: "Да", Description: "prod", Value: "confirm"}}},
				Activity:       []domain.Activity{{Title: "Tool title", Status: domain.ActivityCompleted, DurationMS: new(int64(0))}},
				LegacyActivity: []string{"duplicate trace"},
				Artifacts: []domain.Artifact{
					{Type: domain.ArtifactTypePostmortem, ID: "incident", Label: "Outage"},
					{Type: domain.ArtifactTypePullRequest, URL: "https://github.com/test/repo/pull/42", Label: "PR"},
				}},
			{Role: "system", Content: "Status", LegacyActivity: []string{"Original trace"}},
		},
		ActiveRequest: &domain.ActiveChatRequest{Progress: "Analyzing"},
	}
	for _, tc := range []struct {
		locale string
		labels []string
	}{
		{"ru", []string{
			"## Пользователь\n", "## Ассистент · 15.12.2026 00:30:00 UTC+03:00", "## Система",
			"Всего токенов: 15", "**Варианты ответа**", "**Действия**", "ещё готовил ответ", "Tool title · Выполнено · 0 мс",
		}},
		{"en", []string{
			"## User\n", "## Assistant · 15.12.2026 00:30:00 UTC+03:00", "## System",
			"Total tokens: 15", "**Reply options**", "**Activity**", "still responding", "Tool title · Completed · 0 ms",
		}},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			renderer, err := NewMarkdownRenderer(testAssistantTexts(t, tc.locale).Text, time.FixedZone("MSK", 3*3600),
				weblinks.NewRouter("https://swarm.example", "/swarm"))
			require.NoError(t, err)
			got, err := renderer.Render(history)
			require.NoError(t, err)
			for _, label := range tc.labels {
				assert.Contains(t, got, label)
			}
			assert.Contains(t, got, "https://swarm.example/swarm/overview?assistant=chat-42")
			assert.Contains(t, got, history.Messages[0].Content)
			assert.Contains(t, got, "**prod**\n\n```go\n{{ .Title }}\n[code](/example)\n```")
			assert.Contains(t, got, "[history](https://swarm.example/swarm/realtime?cronHistory=1&stack=prod)")
			assert.Contains(t, got, "- Да — prod")
			assert.Contains(t, got, "- Original trace")
			assert.NotContains(t, got, "duplicate trace")
			assert.Contains(t, got, "[Outage](https://swarm.example/swarm/overview?artifact=incident&assistant=chat-42) (`incident`)")
			assert.Contains(t, got, "[PR](https://github.com/test/repo/pull/42)")
			assert.Contains(t, got, "- Analyzing")
			assert.NotContains(t, got, "0001")
		})
	}
}
