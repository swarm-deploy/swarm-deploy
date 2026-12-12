package assistant

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/artifact"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem"
	postmortemmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
)

// Assistant provides chat execution and persisted chat history.
type Assistant interface {
	// Chat starts or polls an assistant request.
	Chat(ctx context.Context, request ChatRequest) ChatResponse
	// ListChats returns persisted chats ordered by latest activity.
	ListChats(ctx context.Context) ([]ChatSummary, error)
	// GetChat returns one persisted chat with messages.
	GetChat(ctx context.Context, id string) (ChatHistory, bool, error)
	// MarkChatRead clears unread if sequence identifies the latest assistant reply.
	MarkChatRead(ctx context.Context, id string, sequence int) error
	// RenameChat changes the title of an existing persisted chat.
	RenameChat(ctx context.Context, id, title string) (normalizedTitle string, found bool, err error)
	// GetUsage returns recorded token consumption across chats.
	GetUsage(ctx context.Context, from, to time.Time, interval UsageInterval) ([]UsageBucket, error)
	// ListArtifacts returns one stable page of durable assistant artifacts.
	ListArtifacts(ctx context.Context, filter artifact.ListFilter) (artifact.Page, error)
	// GeneratePostmortem creates or regenerates a postmortem from one investigated chat.
	GeneratePostmortem(ctx context.Context, sourceChatID string) (postmortem.GenerationResult, error)
	// GetPostmortem returns one full saved postmortem.
	GetPostmortem(ctx context.Context, id string) (postmortemmodel.Postmortem, error)
	// SearchPostmortems returns compact saved incident history.
	SearchPostmortems(ctx context.Context, filter postmortemmodel.SearchFilter) ([]postmortemmodel.Summary, error)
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
func (a *DisabledAssistant) Chat(_ context.Context, req ChatRequest) ChatResponse {
	return ChatResponse{
		Status:         StatusDisabled,
		ConversationID: req.ConversationID,
		RequestID:      req.RequestID,
		ErrorMessage:   a.texts.Text("chat.disabled"),
	}
}

// ListChats returns no chats for a disabled assistant.
func (*DisabledAssistant) ListChats(_ context.Context) ([]ChatSummary, error) {
	return []ChatSummary{}, nil
}

// GetChat returns no chat for a disabled assistant.
func (*DisabledAssistant) GetChat(_ context.Context, _ string) (ChatHistory, bool, error) {
	return ChatHistory{}, false, nil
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
func (*DisabledAssistant) GetUsage(_ context.Context, _, _ time.Time, _ UsageInterval) ([]UsageBucket, error) {
	return []UsageBucket{}, nil
}

// ListArtifacts returns an empty artifact page when the assistant is disabled.
func (*DisabledAssistant) ListArtifacts(_ context.Context, _ artifact.ListFilter) (artifact.Page, error) {
	return artifact.Page{Artifacts: []artifact.Item{}}, nil
}

// GeneratePostmortem reports that the source chat is unavailable when the assistant is disabled.
func (*DisabledAssistant) GeneratePostmortem(
	_ context.Context, _ string,
) (postmortem.GenerationResult, error) {
	return postmortem.GenerationResult{}, postmortem.ErrChatNotFound
}

// GetPostmortem reports that no saved postmortem is available when the assistant is disabled.
func (*DisabledAssistant) GetPostmortem(_ context.Context, _ string) (postmortemmodel.Postmortem, error) {
	return postmortemmodel.Postmortem{}, postmortem.ErrPostmortemNotFound
}

// SearchPostmortems returns no saved postmortems when the assistant is disabled.
func (*DisabledAssistant) SearchPostmortems(
	_ context.Context, _ postmortemmodel.SearchFilter,
) ([]postmortemmodel.Summary, error) {
	return []postmortemmodel.Summary{}, nil
}
