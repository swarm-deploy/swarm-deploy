package assistant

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
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

func (h *Handler) ListAssistantChats(ctx context.Context) (generated.ListAssistantChatsRes, error) {
	chats, err := h.service.ListChats(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", h.localizer.Text("http.chat_list_failed"), err)
	}

	items := make([]generated.AssistantChatSummary, 0, len(chats))
	for _, chat := range chats {
		items = append(items, toGeneratedAssistantChatSummary(chat))
	}

	return &generated.AssistantChatsResponse{Chats: items}, nil
}

func (h *Handler) GetAssistantChat(
	ctx context.Context,
	params generated.GetAssistantChatParams,
) (generated.GetAssistantChatRes, error) {
	chat, ok, err := h.service.GetChat(ctx, params.ConversationID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", h.localizer.Text("http.chat_read_failed"), err)
	}
	if !ok {
		return nil, httpresponse.WithCode(
			http.StatusNotFound,
			"chat_not_found",
			h.localizer.Format("http.chat_not_found", map[string]any{"ID": params.ConversationID}), err,
		)
	}

	messages := make([]generated.AssistantChatMessage, 0, len(chat.Messages))
	for _, message := range chat.Messages {
		messages = append(messages, generated.AssistantChatMessage{
			Sequence:   message.Sequence,
			CreatedAt:  httpresponse.OptDateTime(message.CreatedAt),
			Role:       toGeneratedAssistantChatMessageRole(message.Role),
			Content:    message.Content,
			Context:    toGeneratedAssistantContexts(message.Context),
			Activity:   toGeneratedAssistantActivity(message.Activity),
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

func (h *Handler) ExportAssistantChatMarkdown(
	ctx context.Context, params generated.ExportAssistantChatMarkdownParams, w http.ResponseWriter,
) error {
	id := params.ConversationID
	document, err := h.service.ExportChatMarkdown(ctx, id)
	if errors.Is(err, assistantdomain.ErrChatNotFound) {
		message := h.localizer.Format("http.chat_not_found", map[string]any{"ID": id})
		return httpresponse.WithCode(
			http.StatusNotFound, "chat_not_found",
			message, err,
		)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", h.localizer.Text("http.chat_read_failed"), err)
	}
	const shortIDLength = 8
	shortID := unsafeFilenameChars.ReplaceAllString(id[:min(len(id), shortIDLength)], "_")
	filename := fmt.Sprintf("chat-%s-%s.md", time.Now().UTC().Format(time.DateOnly), shortID)
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "private, no-store")
	if _, err = io.WriteString(w, document); err != nil {
		slog.WarnContext(ctx, "write chat markdown", "err", err)
	}
	return nil
}

func (h *Handler) MarkAssistantChatRead(
	ctx context.Context,
	request *generated.AssistantChatReadRequest,
	params generated.MarkAssistantChatReadParams,
) (generated.MarkAssistantChatReadRes, error) {
	if err := h.service.MarkChatRead(ctx, params.ConversationID, request.Sequence); err != nil {
		return nil, fmt.Errorf("%s: %w", h.localizer.Text("http.chat_mark_read_failed"), err)
	}
	return &generated.MarkAssistantChatReadNoContent{}, nil
}

func (h *Handler) RenameAssistantChat(
	ctx context.Context,
	request *generated.AssistantChatTitleRequest,
	params generated.RenameAssistantChatParams,
) (generated.RenameAssistantChatRes, error) {
	title, found, err := h.service.RenameChat(ctx, params.ConversationID, request.Title)
	switch {
	case errors.Is(err, assistantdomain.ErrConversationIDRequired):
		return nil, httpresponse.WithCode(
			http.StatusBadRequest,
			"invalid_argument",
			h.localizer.Text("http.chat_id_required"), err,
		)
	case errors.Is(err, assistantdomain.ErrChatTitleRequired):
		return nil, httpresponse.WithCode(
			http.StatusBadRequest,
			"invalid_argument",
			h.localizer.Text("http.chat_title_required"), err,
		)
	case errors.Is(err, assistantdomain.ErrChatTitleTooLong):
		return nil, httpresponse.WithCode(
			http.StatusBadRequest,
			"invalid_argument",
			h.localizer.Text("http.chat_title_too_long"), err,
		)
	case err != nil:
		slog.ErrorContext(
			ctx,
			"[assistant] failed to rename chat",
			slog.String("conversation_id", params.ConversationID),
			slog.Any("err", err),
		)
		return nil, httpresponse.WithCode(
			http.StatusInternalServerError,
			"internal_error",
			h.localizer.Text("http.chat_rename_failed"), err,
		)
	case !found:
		return nil, httpresponse.WithCode(
			http.StatusNotFound,
			"chat_not_found",
			h.localizer.Format("http.chat_not_found", map[string]any{"ID": params.ConversationID}), err,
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
		RequestID:   request.RequestID,
		Cancellable: request.Cancellable,
		Activity:    toGeneratedAssistantActivity(request.Activity),
		Progress:    httpresponse.OptString(request.Progress),
	})
}

// GetAssistantUsage returns recorded token usage across chats.
func (h *Handler) GetAssistantUsage(
	ctx context.Context,
	params generated.GetAssistantUsageParams,
) (generated.GetAssistantUsageRes, error) {
	if !params.From.Before(params.To) {
		return nil, httpresponse.WithCode(
			http.StatusBadRequest, "invalid_time_range",
			h.localizer.Text("http.usage_invalid_range"), nil,
		)
	}

	buckets, err := h.service.GetUsage(ctx, params.From, params.To, assistantdomain.UsageInterval(params.Interval))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", h.localizer.Text("http.usage_failed"), err)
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
