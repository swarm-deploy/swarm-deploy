package chat

import (
	"context"
	_ "embed"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/markdown"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
)

//go:embed templates/chat.md
var chatTemplate string

// NewMarkdownRenderer compiles the chat template with the installation's locale, timezone and UI links.
func NewMarkdownRenderer(
	text func(string) string, zone *time.Location, router weblinks.Router,
) (*markdown.Renderer, error) {
	return markdown.NewRenderer(chatTemplate, template.FuncMap{
		"t":              text,
		"date":           func(at time.Time) string { return at.In(zone).Format("02.01.2006 15:04:05 UTC-07:00") },
		"chatURL":        router.AssistantChat,
		"cronHistoryURL": router.CronHistory,
		"content": func(message domain.ChatMessage) string {
			if message.Role != "assistant" {
				return message.Content
			}
			return expandLinks(message.Content, router)
		},
		"artifactURL": func(chatID string, artifact domain.Artifact) string {
			if artifact.Type == domain.ArtifactTypePostmortem && artifact.ID != "" {
				return router.AssistantArtifact(chatID, artifact.ID)
			}
			return router.Resolve(artifact.URL)
		},
	})
}

// Match code examples first so links inside them remain literal.
var codeOrLink = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~|`[^`]*`|" + `\[[^\]\n]+\]\(/[^)\s]+\)`)

func expandLinks(content string, router weblinks.Router) string {
	return codeOrLink.ReplaceAllStringFunc(content, func(match string) string {
		if !strings.HasPrefix(match, "[") {
			return match
		}
		label, path, _ := strings.Cut(match, "](")
		return label + "](" + router.Resolve(strings.TrimSuffix(path, ")")) + ")"
	})
}

// ExportChatMarkdown uses the same public history as the UI, including any active request.
func (s *Service) ExportChatMarkdown(ctx context.Context, id string) (string, error) {
	history, found, err := s.GetChat(ctx, id)
	if err != nil {
		return "", err
	}
	if !found {
		return "", domain.ErrChatNotFound
	}
	return s.config.MarkdownRenderer.Render(history)
}
