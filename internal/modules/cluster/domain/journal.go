package domain

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrJournalEventNotFound means that the event is unknown or no longer retained.
	ErrJournalEventNotFound = errors.New("journal event not found")
	// ErrJournalQueryInvalid means that the journal rejected the query.
	ErrJournalQueryInvalid = errors.New("invalid journal query")
	// ErrJournalUnavailable means that the configured journal cannot serve the request.
	ErrJournalUnavailable = errors.New("journal unavailable")
)

// JournalSeverity is the technical significance assigned by Node Journal.
type JournalSeverity string

const (
	// JournalSeverityInfo identifies normal lifecycle activity.
	JournalSeverityInfo JournalSeverity = "info"
	// JournalSeverityWarning identifies activity that deserves attention.
	JournalSeverityWarning JournalSeverity = "warning"
	// JournalSeverityError identifies a failed or abnormal operation.
	JournalSeverityError JournalSeverity = "error"
	// JournalSeverityCritical identifies a severe collector or runtime failure.
	JournalSeverityCritical JournalSeverity = "critical"
)

// JournalEvent is one normalized Docker event retained by Node Journal.
type JournalEvent struct {
	// ID is the server-assigned event identifier.
	ID string
	// ProducerID identifies the node-agent spool that sent the event.
	ProducerID string
	// NodeID identifies the affected node for node events, otherwise the producing node.
	NodeID string
	// Sequence is the producer-local durable ordering position.
	Sequence uint64
	// OccurredAt is the source timestamp reported by Docker.
	OccurredAt time.Time
	// ReceivedAt is the Node Journal receipt timestamp.
	ReceivedAt time.Time
	// Source identifies the collector protocol.
	Source string
	// Scope is the Docker event scope.
	Scope string
	// ObjectType identifies the affected Docker object category.
	ObjectType string
	// Action is the normalized Docker action.
	Action string
	// ActorID identifies the affected Docker object.
	ActorID string
	// ActorName is the best available object name.
	ActorName string
	// StackName is the optional Swarm stack name.
	StackName string
	// ServiceName is the optional Swarm service name.
	ServiceName string
	// TaskID is the optional Swarm task identifier.
	TaskID string
	// TaskName is the optional Swarm task name.
	TaskName string
	// ContainerID is the optional Docker container identifier.
	ContainerID string
	// Image is the optional container image reference.
	Image string
	// ExitCode is present when Docker reported a container exit status.
	ExitCode *int32
	// Attributes contains normalized Docker event metadata.
	Attributes map[string]string
	// Severity is the technical significance assigned at ingestion.
	Severity JournalSeverity
	// SeverityReason is the stable classifier reason.
	SeverityReason string
	// Classifier identifies the classifier version used at ingestion.
	Classifier string
}

// JournalQuery selects a cursor-paginated Node Journal timeline.
type JournalQuery struct {
	// From is the inclusive lower time bound.
	From time.Time
	// To is the optional inclusive upper time bound.
	To *time.Time
	// Ascending requests chronological order; false preserves existing newest-first reads.
	Ascending bool
	// NodeIDs selects exact affected or producing node IDs, as stored by Node Journal.
	NodeIDs []string
	// StackNames selects exact stack names.
	StackNames []string
	// ServiceNames selects exact service names.
	ServiceNames []string
	// TaskIDs selects exact Swarm task IDs.
	TaskIDs []string
	// ObjectTypes selects exact Docker object categories.
	ObjectTypes []string
	// MinimumSeverity is an inclusive technical-severity threshold.
	MinimumSeverity JournalSeverity
	// Limit bounds one response page.
	Limit int
	// Cursor is the opaque token returned by the previous page.
	Cursor string
}

// JournalEventPage is one cursor-paginated event page.
type JournalEventPage struct {
	// Events contains ordered journal records.
	Events []JournalEvent
	// NextCursor is empty when there is no following page.
	NextCursor string
}

//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=journal.go -destination=journalmock/mock_reader.go -package=journalmock

// JournalReader exposes the optional Node Journal read API.
type JournalReader interface {
	// SearchEvents reads one filtered timeline page.
	SearchEvents(context.Context, JournalQuery) (JournalEventPage, error)
	// GetEvent reads one complete event.
	GetEvent(context.Context, string) (JournalEvent, error)
}
