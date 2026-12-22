package handlers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

func (h *handler) ListAssistantChats(ctx context.Context) (generated.ListAssistantChatsRes, error) {
	chats, err := h.assistant.ListChats(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", h.assistantTexts.Text("http.chat_list_failed"), err)
	}

	items := make([]generated.AssistantChatSummary, 0, len(chats))
	for _, chat := range chats {
		items = append(items, toGeneratedAssistantChatSummary(chat))
	}

	return &generated.AssistantChatsResponse{Chats: items}, nil
}

func (h *handler) GetAssistantChat(
	ctx context.Context,
	params generated.GetAssistantChatParams,
) (generated.GetAssistantChatRes, error) {
	chat, ok, err := h.assistant.GetChat(ctx, params.ConversationID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", h.assistantTexts.Text("http.chat_read_failed"), err)
	}
	if !ok {
		return nil, withStatusError(
			http.StatusNotFound,
			errors.New(h.assistantTexts.Format("http.chat_not_found", map[string]any{"ID": params.ConversationID})),
		)
	}

	messages := make([]generated.AssistantChatMessage, 0, len(chat.Messages))
	for _, message := range chat.Messages {
		messages = append(messages, generated.AssistantChatMessage{
			Sequence:   message.Sequence,
			CreatedAt:  toOptDateTime(message.CreatedAt),
			Role:       toGeneratedAssistantChatMessageRole(message.Role),
			Content:    message.Content,
			Context:    toGeneratedAssistantContexts(message.Context),
			Activity:   append([]string(nil), message.Activity...),
			Selection:  toGeneratedAssistantSelection(message.Selection),
			Navigation: h.toGeneratedAssistantNavigation(message.Navigation),
			Artifacts:  toGeneratedAssistantArtifacts(message.Artifacts),
		})
	}

	return &generated.AssistantChatHistory{
		ID:                    chat.ID,
		Title:                 chat.Title,
		CreatedAt:             chat.CreatedAt,
		UpdatedAt:             chat.UpdatedAt,
		Unread:                chat.Unread,
		ReadOnly:              chat.ReadOnly,
		IncidentInvestigation: chat.IncidentInvestigation,
		TokenUsage:            toGeneratedAssistantTokenUsage(chat.Usage),
		Messages:              messages,
		ActiveRequest:         toGeneratedAssistantActiveChatRequest(chat.ActiveRequest),
	}, nil
}

var unsafeFilenameChars = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

func (h *handler) ExportAssistantChatMarkdown(
	ctx context.Context, params generated.ExportAssistantChatMarkdownParams, w http.ResponseWriter,
) error {
	id := params.ConversationID
	document, err := h.assistant.ExportChatMarkdown(ctx, id)
	if errors.Is(err, assistantdomain.ErrChatNotFound) {
		message := h.assistantTexts.Format("http.chat_not_found", map[string]any{"ID": id})
		return withStatusError(http.StatusNotFound, errors.New(message))
	}
	if err != nil {
		return fmt.Errorf("%s: %w", h.assistantTexts.Text("http.chat_read_failed"), err)
	}
	const shortIDLength = 8
	shortID := unsafeFilenameChars.ReplaceAllString(id[:min(len(id), shortIDLength)], "_")
	filename := fmt.Sprintf("chat-%s-%s.md", time.Now().UTC().Format(time.DateOnly), shortID)
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "private, no-store")
	if _, err = io.WriteString(w, document); err != nil {
		return fmt.Errorf("write chat markdown: %w", err)
	}
	return nil
}

func (h *handler) MarkAssistantChatRead(
	ctx context.Context,
	request *generated.AssistantChatReadRequest,
	params generated.MarkAssistantChatReadParams,
) (generated.MarkAssistantChatReadRes, error) {
	if err := h.assistant.MarkChatRead(ctx, params.ConversationID, request.Sequence); err != nil {
		return nil, fmt.Errorf("%s: %w", h.assistantTexts.Text("http.chat_mark_read_failed"), err)
	}
	return &generated.MarkAssistantChatReadNoContent{}, nil
}

func (h *handler) RenameAssistantChat(
	ctx context.Context,
	request *generated.AssistantChatTitleRequest,
	params generated.RenameAssistantChatParams,
) (generated.RenameAssistantChatRes, error) {
	title, found, err := h.assistant.RenameChat(ctx, params.ConversationID, request.Title)
	switch {
	case errors.Is(err, assistantdomain.ErrConversationIDRequired):
		return nil, withStatusError(
			http.StatusBadRequest,
			errors.New(h.assistantTexts.Text("http.chat_id_required")),
		)
	case errors.Is(err, assistantdomain.ErrChatTitleRequired):
		return nil, withStatusError(
			http.StatusBadRequest,
			errors.New(h.assistantTexts.Text("http.chat_title_required")),
		)
	case errors.Is(err, assistantdomain.ErrChatTitleTooLong):
		return nil, withStatusError(
			http.StatusBadRequest,
			errors.New(h.assistantTexts.Text("http.chat_title_too_long")),
		)
	case err != nil:
		slog.ErrorContext(
			ctx,
			"[assistant] failed to rename chat",
			slog.String("conversation_id", params.ConversationID),
			slog.Any("err", err),
		)
		return nil, withStatusError(
			http.StatusInternalServerError,
			errors.New(h.assistantTexts.Text("http.chat_rename_failed")),
		)
	case !found:
		return nil, withStatusError(
			http.StatusNotFound,
			errors.New(h.assistantTexts.Format("http.chat_not_found", map[string]any{"ID": params.ConversationID})),
		)
	default:
		return &generated.AssistantChatTitleResponse{Title: title}, nil
	}
}

func toGeneratedAssistantActiveChatRequest(
	request *assistantdomain.ActiveChatRequest,
) generated.OptAssistantActiveChatRequest {
	if request == nil {
		return generated.OptAssistantActiveChatRequest{}
	}

	return generated.NewOptAssistantActiveChatRequest(generated.AssistantActiveChatRequest{
		RequestID: request.RequestID,
		Activity:  append([]string(nil), request.Activity...),
	})
}

// GetAssistantUsage returns recorded token usage across chats.
func (h *handler) GetAssistantUsage(
	ctx context.Context,
	params generated.GetAssistantUsageParams,
) (generated.GetAssistantUsageRes, error) {
	if !params.From.Before(params.To) {
		return nil, withStatusError(http.StatusBadRequest, errors.New(h.assistantTexts.Text("http.usage_invalid_range")))
	}

	buckets, err := h.assistant.GetUsage(ctx, params.From, params.To, assistantdomain.UsageInterval(params.Interval))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", h.assistantTexts.Text("http.usage_failed"), err)
	}

	items := make([]generated.AssistantUsageBucket, 0, len(buckets))
	for _, bucket := range buckets {
		items = append(items, generated.AssistantUsageBucket{
			Start: bucket.Start, InputTokens: bucket.InputTokens,
			OutputTokens: bucket.OutputTokens, TotalTokens: bucket.TotalTokens,
		})
	}
	return &generated.AssistantUsageResponse{Buckets: items}, nil
}

func toGeneratedAssistantChatSummary(chat assistantdomain.ChatSummary) generated.AssistantChatSummary {
	return generated.AssistantChatSummary{
		ID:                    chat.ID,
		Title:                 chat.Title,
		CreatedAt:             chat.CreatedAt,
		UpdatedAt:             chat.UpdatedAt,
		Unread:                chat.Unread,
		ReadOnly:              chat.ReadOnly,
		IncidentInvestigation: chat.IncidentInvestigation,
		TokenUsage:            toGeneratedAssistantTokenUsage(chat.Usage),
		PrimaryArtifact:       toGeneratedAssistantArtifact(chat.PrimaryArtifact),
	}
}

func toGeneratedAssistantTokenUsage(usage *assistantdomain.TokenUsage) generated.OptAssistantTokenUsage {
	if usage == nil {
		return generated.OptAssistantTokenUsage{}
	}

	return generated.NewOptAssistantTokenUsage(generated.AssistantTokenUsage{
		InputTokens:  usage.InputTokens,
		OutputTokens: usage.OutputTokens,
		TotalTokens:  usage.TotalTokens,
	})
}

func toGeneratedAssistantChatMessageRole(role string) generated.AssistantChatMessageRole {
	switch role {
	case "assistant":
		return generated.AssistantChatMessageRoleAssistant
	case "system":
		return generated.AssistantChatMessageRoleSystem
	case "user":
		fallthrough
	default:
		return generated.AssistantChatMessageRoleUser
	}
}
