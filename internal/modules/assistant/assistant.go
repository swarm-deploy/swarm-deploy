package assistant

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
)

// Assistant provides chat execution and persisted chat history.
type Assistant interface {
	// Chat starts or polls an assistant request.
	Chat(ctx context.Context, request domain.ChatRequest) domain.ChatResponse
	// CancelChat stops the specified request without affecting later replies.
	CancelChat(conversationID, requestID string) error
	// ListChats returns persisted chats ordered by latest activity.
	ListChats(ctx context.Context) ([]domain.ChatSummary, error)
	// GetChat returns one persisted chat with messages.
	GetChat(ctx context.Context, id string) (domain.ChatHistory, bool, error)
	// ExportChatMarkdown renders a snapshot without changing read state.
	ExportChatMarkdown(ctx context.Context, id string) (string, error)
	// MarkChatRead clears unread if sequence identifies the latest assistant reply.
	MarkChatRead(ctx context.Context, id string, sequence int) error
	// RenameChat changes the title of an existing persisted chat.
	RenameChat(ctx context.Context, id, title string) (normalizedTitle string, found bool, err error)
	// GetUsage returns recorded token consumption across chats.
	GetUsage(ctx context.Context, from, to time.Time, interval domain.UsageInterval) ([]domain.UsageBucket, error)
	// ListArtifacts returns one stable page of durable assistant artifacts.
	ListArtifacts(ctx context.Context, filter domain.ArtifactListFilter) (domain.ArtifactPage, error)
	// GeneratePostmortem creates or regenerates a postmortem from one investigated chat.
	GeneratePostmortem(ctx context.Context, sourceChatID string) (domain.PostmortemGenerationResult, error)
	// GetPostmortem returns one full saved postmortem.
	GetPostmortem(ctx context.Context, id string) (domain.Postmortem, error)
	// SearchPostmortems returns compact saved incident history.
	SearchPostmortems(ctx context.Context, filter domain.PostmortemSearchFilter) ([]domain.PostmortemSummary, error)
}

// DisabledAssistant is used when assistant support is disabled.
type DisabledAssistant struct {
	texts *texts.Localizer
}

// NewDisabledAssistant creates the disabled implementation with localized responses.
func NewDisabledAssistant(localizer *texts.Localizer) *DisabledAssistant {
	return &DisabledAssistant{texts: localizer}
}

// Chat returns a disabled response.
func (a *DisabledAssistant) Chat(_ context.Context, req domain.ChatRequest) domain.ChatResponse {
	return domain.ChatResponse{
		Status:         domain.StatusDisabled,
		ConversationID: req.ConversationID,
		RequestID:      req.RequestID,
		ErrorMessage:   a.texts.Text("chat.disabled"),
	}
}

// CancelChat reports that a disabled assistant has no running requests.
func (*DisabledAssistant) CancelChat(_, _ string) error { return domain.ErrChatNotFound }

// ListChats returns no chats for a disabled assistant.
func (*DisabledAssistant) ListChats(_ context.Context) ([]domain.ChatSummary, error) {
	return []domain.ChatSummary{}, nil
}

// GetChat returns no chat for a disabled assistant.
func (*DisabledAssistant) GetChat(_ context.Context, _ string) (domain.ChatHistory, bool, error) {
	return domain.ChatHistory{}, false, nil
}

// ExportChatMarkdown reports that the source chat is unavailable.
func (*DisabledAssistant) ExportChatMarkdown(_ context.Context, _ string) (string, error) {
	return "", domain.ErrChatNotFound
}

// MarkChatRead does nothing when the assistant is disabled.
func (*DisabledAssistant) MarkChatRead(_ context.Context, _ string, _ int) error {
	return nil
}

// RenameChat reports that chats do not exist when the assistant is disabled.
func (*DisabledAssistant) RenameChat(_ context.Context, _, _ string) (string, bool, error) {
	return "", false, nil
}

// GetUsage returns no usage for a disabled assistant.
func (*DisabledAssistant) GetUsage(
	_ context.Context, _, _ time.Time, _ domain.UsageInterval,
) ([]domain.UsageBucket, error) {
	return []domain.UsageBucket{}, nil
}

// ListArtifacts returns an empty artifact page when the assistant is disabled.
func (*DisabledAssistant) ListArtifacts(_ context.Context, _ domain.ArtifactListFilter) (domain.ArtifactPage, error) {
	return domain.ArtifactPage{Artifacts: []domain.ArtifactItem{}}, nil
}

// GeneratePostmortem reports that the source chat is unavailable when the assistant is disabled.
func (*DisabledAssistant) GeneratePostmortem(
	_ context.Context, _ string,
) (domain.PostmortemGenerationResult, error) {
	return domain.PostmortemGenerationResult{}, domain.ErrChatNotFound
}

// GetPostmortem reports that no saved postmortem is available when the assistant is disabled.
func (*DisabledAssistant) GetPostmortem(_ context.Context, _ string) (domain.Postmortem, error) {
	return domain.Postmortem{}, domain.ErrPostmortemNotFound
}

// SearchPostmortems returns no saved postmortems when the assistant is disabled.
func (*DisabledAssistant) SearchPostmortems(
	_ context.Context, _ domain.PostmortemSearchFilter,
) ([]domain.PostmortemSummary, error) {
	return []domain.PostmortemSummary{}, nil
}
