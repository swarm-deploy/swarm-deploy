package domain

import (
	"errors"
	"time"
)

const (
	// DefaultPostmortemSearchLimit is the default compact postmortem result count.
	DefaultPostmortemSearchLimit = 20
	// MaxPostmortemSearchLimit is the hard compact postmortem result count.
	MaxPostmortemSearchLimit = 50
)

// PostmortemErrorCode identifies a postmortem domain failure.
type PostmortemErrorCode string

const (
	// PostmortemErrorCodeChatNotFound indicates that the source chat does not exist.
	PostmortemErrorCodeChatNotFound PostmortemErrorCode = "chat_not_found"
	// PostmortemErrorCodeInvestigationRequired indicates that the source chat was not marked by a diagnostic tool.
	PostmortemErrorCodeInvestigationRequired PostmortemErrorCode = "incident_investigation_required"
	// PostmortemErrorCodePostmortemNotFound indicates that a postmortem does not exist.
	PostmortemErrorCodePostmortemNotFound PostmortemErrorCode = "postmortem_not_found"
	// PostmortemErrorCodeInvalidTimeRange indicates a non-increasing search period.
	PostmortemErrorCodeInvalidTimeRange PostmortemErrorCode = "invalid_time_range"
	// PostmortemErrorCodeChatBusy indicates that the source chat is currently generating another reply.
	PostmortemErrorCodeChatBusy PostmortemErrorCode = "chat_busy"
)

// PostmortemDomainError is a typed postmortem domain error.
type PostmortemDomainError struct {
	// Code identifies the stable domain failure code.
	Code PostmortemErrorCode
}

// Error returns a stable safe error message.
func (e *PostmortemDomainError) Error() string { return string(e.Code) }

// IsPostmortemDomainError reports whether err carries the given postmortem domain error code.
func IsPostmortemDomainError(err error, code PostmortemErrorCode) bool {
	var target *PostmortemDomainError
	return errors.As(err, &target) && target.Code == code
}

var (
	// ErrChatNotFound indicates that the source chat does not exist.
	ErrChatNotFound = &PostmortemDomainError{Code: PostmortemErrorCodeChatNotFound}
	// ErrIncidentInvestigationRequired rejects generation for a normal chat.
	ErrIncidentInvestigationRequired = &PostmortemDomainError{Code: PostmortemErrorCodeInvestigationRequired}
	// ErrPostmortemNotFound indicates that a postmortem does not exist.
	ErrPostmortemNotFound = &PostmortemDomainError{Code: PostmortemErrorCodePostmortemNotFound}
	// ErrInvalidTimeRange indicates a non-increasing search period.
	ErrInvalidTimeRange = &PostmortemDomainError{Code: PostmortemErrorCodeInvalidTimeRange}
	// ErrChatBusy indicates that the source chat is currently generating another reply.
	ErrChatBusy = &PostmortemDomainError{Code: PostmortemErrorCodeChatBusy}
)

// CorrectiveActionStatus identifies the current state of a corrective action.
type CorrectiveActionStatus string

const (
	// CorrectiveActionStatusUnknown means the available evidence does not establish progress.
	CorrectiveActionStatusUnknown CorrectiveActionStatus = "unknown"
	// CorrectiveActionStatusPlanned means the action has not been completed.
	CorrectiveActionStatusPlanned CorrectiveActionStatus = "planned"
	// CorrectiveActionStatusInProgress means work on the action is ongoing.
	CorrectiveActionStatusInProgress CorrectiveActionStatus = "in_progress"
	// CorrectiveActionStatusCompleted means the evidence explicitly establishes completion.
	CorrectiveActionStatusCompleted CorrectiveActionStatus = "completed"
)

// TimelineEntry records one established or explicitly assumed incident event.
type TimelineEntry struct {
	// At is the event time when a message or tool result establishes it.
	At *time.Time `json:"at,omitempty"`
	// Description describes the event.
	Description string `json:"description"`
	// Assumption marks an inference rather than an established fact.
	Assumption bool `json:"assumption"`
}

// CorrectiveAction describes follow-up work without implying completion.
type CorrectiveAction struct {
	// Description describes the action.
	Description string `json:"description"`
	// Status reports known progress and remains unknown when evidence is absent.
	Status CorrectiveActionStatus `json:"status"`
	// Owner is the responsible party when explicitly known.
	Owner string `json:"owner,omitempty"`
	// DueAt is the due time when explicitly known.
	DueAt *time.Time `json:"due_at,omitempty"`
}

// PostmortemReferences contains known incident identifiers extracted from tool evidence.
type PostmortemReferences struct {
	// AlertIDs contains known alert identifiers.
	AlertIDs []string `json:"alert_ids"`
	// DeploymentIDs contains known deployment identifiers.
	DeploymentIDs []string `json:"deployment_ids"`
}

// Postmortem is the durable structured record of one investigated incident.
type Postmortem struct {
	// ID identifies the postmortem.
	ID string `json:"id"`
	// SourceChatID identifies the incident-investigation chat.
	SourceChatID string `json:"source_chat_id"`
	// Title is the document title.
	Title string `json:"title"`
	// Summary is a compact incident description.
	Summary string `json:"summary"`
	// Resources contains affected stacks and services.
	Resources []Resource `json:"resources"`
	// Impact describes user or system consequences established by evidence.
	Impact string `json:"impact"`
	// Timeline contains established events and explicit assumptions.
	Timeline []TimelineEntry `json:"timeline"`
	// RootCause describes the cause when known.
	RootCause string `json:"root_cause"`
	// Resolution describes how the incident was resolved when known.
	Resolution string `json:"resolution"`
	// CorrectiveActions contains follow-up work and explicit progress states.
	CorrectiveActions []CorrectiveAction `json:"corrective_actions"`
	// References contains known alert and deployment identifiers.
	References PostmortemReferences `json:"references"`
	// Markdown is the rendered complete postmortem document.
	Markdown string `json:"markdown"`
	// IncidentStartedAt is the incident start time when reliably established.
	IncidentStartedAt *time.Time `json:"incident_started_at,omitempty"`
	// IncidentEndedAt is the incident completion time when reliably established.
	IncidentEndedAt *time.Time `json:"incident_ended_at,omitempty"`
	// CreatedAt is the first generation time.
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is the latest regeneration time.
	UpdatedAt time.Time `json:"updated_at"`
}

// PostmortemSummary contains compact postmortem search data.
type PostmortemSummary struct {
	// ID identifies the postmortem.
	ID string `json:"id"`
	// SourceChatID identifies the source incident-investigation chat.
	SourceChatID string `json:"source_chat_id"`
	// Title is the document title.
	Title string `json:"title"`
	// Summary is the compact incident description.
	Summary string `json:"summary"`
	// Resources contains affected stacks and services.
	Resources []Resource `json:"resources"`
	// IncidentStartedAt is the incident start time when known.
	IncidentStartedAt *time.Time `json:"incident_started_at,omitempty"`
	// CreatedAt is the first generation time.
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is the latest regeneration time.
	UpdatedAt time.Time `json:"updated_at"`
}

// PostmortemSearchFilter selects compact postmortem results.
type PostmortemSearchFilter struct {
	// Query performs lexical matching over saved postmortem fields.
	Query string
	// Stack selects an exact affected stack.
	Stack string
	// Service selects an exact affected service.
	Service string
	// From selects incidents at or after this time using incident start or creation time.
	From *time.Time
	// To selects incidents before this time using incident start or creation time.
	To *time.Time
	// Limit bounds the result count.
	Limit int
}

// PostmortemGenerationResult contains the saved postmortem and its atomically persisted message artifact.
type PostmortemGenerationResult struct {
	// UnpersistedUsage lets the chat account for provider work if generation stopped before saving.
	UnpersistedUsage TokenUsage `json:"-"`
	// Postmortem is the saved current record for the source chat.
	Postmortem Postmortem `json:"-"`
	// Artifact is the compact message artifact persisted with the result.
	Artifact Artifact `json:"artifact"`
	// Answer is the short persisted assistant reply.
	Answer string `json:"answer"`
	// AnswerSequence identifies the persisted assistant reply.
	AnswerSequence int `json:"answer_sequence"`
}

// CurrentInvestigation carries trusted in-flight evidence from assistant orchestration, never model arguments.
type CurrentInvestigation struct {
	// ToolCalls contains preceding tool results for the current turn.
	ToolCalls []ToolCall
	// Investigated reports whether an incident-investigation tool succeeded in this turn.
	Investigated bool
}
