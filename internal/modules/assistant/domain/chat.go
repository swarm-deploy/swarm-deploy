package domain

import (
	"errors"
	"time"
)

// Status is an assistant chat run state.
type Status string

const (
	// StatusInProgress means response generation is still running.
	StatusInProgress Status = "in_progress"
	// StatusCompleted means response generation has completed successfully.
	StatusCompleted Status = "completed"
	// StatusCancelled means the user stopped generation before the reply was committed.
	StatusCancelled Status = "cancelled"
	// StatusFailed means response generation has failed with an error.
	StatusFailed Status = "failed"
	// StatusRejected means request was rejected by safety guard.
	StatusRejected Status = "rejected"
	// StatusDisabled means assistant feature is disabled in configuration.
	StatusDisabled Status = "disabled"
)

const (
	// ChatOutcomeOperationBlocked means a requested operation was not started.
	ChatOutcomeOperationBlocked = "operation_blocked"
	// ChatRestrictionReadOnly means the chat does not permit state-changing operations.
	ChatRestrictionReadOnly = "read_only"
)

var (
	// ErrNotCancellable means execution has already committed to an operation or reply.
	ErrNotCancellable = errors.New("assistant request can no longer be cancelled")

	// ErrConversationIDRequired indicates that a chat operation has no conversation ID.
	ErrConversationIDRequired = errors.New("assistant conversation id is required")
	// ErrChatTitleRequired indicates that a chat title is empty after trimming surrounding whitespace.
	ErrChatTitleRequired = errors.New("assistant chat title is required")
	// ErrChatTitleTooLong indicates that a chat title exceeds the Unicode code point limit.
	ErrChatTitleTooLong = errors.New("assistant chat title is too long")
)

// ChatRequest holds input for starting or polling an assistant run.
type ChatRequest struct {
	// ConversationID identifies a multi-message conversation thread.
	ConversationID string
	// RequestID identifies a single assistant run used for polling.
	RequestID string
	// Message is a user message for a new run.
	Message string
	// Context is the ordered snapshot of attached references.
	Context []MessageContext `json:"context,omitempty"`
	// Title is the optional initial title used only when the chat is first persisted.
	Title string
	// CreatedBy is the authenticated username to use if the chat is first persisted by this run.
	CreatedBy string
	// ReadOnly creates a chat where writable assistant tools are disabled.
	ReadOnly bool
	// WaitTimeoutMS is a server-side long-poll wait timeout in milliseconds.
	WaitTimeoutMS int
}

// ChatResponse is a chat API response payload.
type ChatResponse struct {
	// Cancellable reports whether the user can still stop generation.
	Cancellable bool `json:"cancellable"`
	// RequestError reports an attachment error separately from run status.
	RequestError error `json:"-"`
	// Status is a run state.
	Status Status
	// ConversationID identifies a conversation.
	ConversationID string
	// RequestID identifies a run.
	RequestID string
	// ReadOnly reports the mode when the chat has been identified.
	ReadOnly *bool
	// Outcome is a machine-readable result when the request completed without performing the requested action.
	Outcome string
	// Restriction identifies the policy that produced Outcome.
	Restriction string
	// Operation identifies the requested operation associated with Outcome.
	Operation string
	// Answer is a final assistant answer for completed runs.
	Answer string
	// AnswerSequence identifies the stored reply when a completed run has persistent history.
	AnswerSequence *int
	// ErrorMessage contains a user-safe error when run failed or was rejected.
	ErrorMessage string
	// PollAfterMS is a suggested delay before next poll request.
	PollAfterMS int
	// Activity is the ordered snapshot of visible tool calls.
	Activity []Activity
	// Progress is a localized generation stage for an active request.
	Progress string
	// Selection contains structured reply options for completed runs.
	Selection *Selection
	// Navigation contains destinations for the completed run.
	Navigation []Navigation
	// Artifacts contains structured outputs produced by a completed run.
	Artifacts []Artifact
}

// ChatMessage is a user-visible persisted chat message.
type ChatMessage struct {
	// Sequence identifies this persisted turn within its chat.
	Sequence int `json:"sequence"`
	// CreatedAt is the message timestamp, or zero for legacy messages without one.
	CreatedAt time.Time `json:"created_at,omitempty"`
	// Role is a participant role.
	Role string `json:"role"`
	// Content is the message text.
	Content string `json:"content"`
	// Context contains the references attached to this user message.
	Context []MessageContext `json:"context,omitempty"`
	// Activity is the ordered list of visible tool calls.
	Activity []Activity `json:"activity,omitempty"`
	// LegacyActivity is original export text for turns saved before structured activity.
	LegacyActivity []string `json:"-"`
	// Selection contains structured reply options for assistant messages.
	Selection *Selection `json:"selection,omitempty"`
	// Navigation contains destinations selected by the operation.
	Navigation []Navigation `json:"navigation,omitempty"`
	// Artifacts contains structured outputs produced by an assistant operation.
	Artifacts []Artifact `json:"artifacts,omitempty"`
}

// ChatHistory contains a persisted assistant chat and its messages.
type ChatHistory struct {
	// ID identifies the chat.
	ID string `json:"id"`
	// Title is derived from the first user message or set manually by a user.
	Title string `json:"title"`
	// CreatedAt is the chat creation timestamp.
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is the timestamp of the latest message.
	UpdatedAt time.Time `json:"updated_at"`
	// Unread indicates that the latest persisted assistant reply is unread.
	Unread bool `json:"unread"`
	// ReadOnly indicates that writable assistant tools are disabled for the chat.
	ReadOnly bool `json:"read_only"`
	// IncidentInvestigation indicates that the chat contains an incident investigation.
	IncidentInvestigation bool `json:"incident_investigation"`
	// Usage contains aggregate token consumption when reported by the model provider.
	Usage *TokenUsage `json:"token_usage,omitempty"`
	// Messages contains the full persisted user-visible history.
	Messages []ChatMessage `json:"messages"`
	// ActiveRequest describes a reply that is still being generated, so clients can resume polling.
	ActiveRequest *ActiveChatRequest `json:"active_request,omitempty"`
}

// ActiveChatRequest describes an unfinished assistant request of a chat.
type ActiveChatRequest struct {
	// Cancellable reports whether the user can still stop generation.
	Cancellable bool `json:"cancellable"`
	// RequestID identifies the run to poll.
	RequestID string `json:"request_id"`
	// Activity is the ordered snapshot of visible tool calls.
	Activity []Activity `json:"activity,omitempty"`
	// Progress is a localized generation stage for this request.
	Progress string `json:"progress,omitempty"`
}
