package domain

import (
	"errors"
	"time"
)

const (
	// DefaultArtifactSearchLimit is the default compact artifact result count.
	DefaultArtifactSearchLimit = 20
	// MaxArtifactSearchLimit is the hard compact artifact result count.
	MaxArtifactSearchLimit = 50
)

// ErrInvalidArtifactCursor means an artifact list cursor is malformed or unsupported.
var ErrInvalidArtifactCursor = errors.New("invalid assistant artifact cursor")

// Resource identifies a stack or service associated with an artifact or postmortem.
type Resource struct {
	// Stack is the stack name when known.
	Stack string `json:"stack"`
	// Service is the Compose service name when known.
	Service string `json:"service,omitempty"`
}

// ArtifactItem is one compact artifact catalog entry.
type ArtifactItem struct {
	// ID identifies the durable artifact.
	ID string `json:"id"`
	// Type is the extensible artifact kind.
	Type string `json:"type"`
	// Label is the user-visible artifact name.
	Label string `json:"label"`
	// Summary is optional compact context about the artifact.
	Summary string `json:"summary"`
	// URL opens the artifact in an external system when available.
	URL string `json:"url"`
	// SourceChatID identifies the chat that produced the artifact.
	SourceChatID string `json:"source_chat_id"`
	// SourceChatTitle is the current title of the source chat.
	SourceChatTitle string `json:"source_chat_title"`
	// TurnSequence identifies the source turn when known.
	TurnSequence *int `json:"turn_sequence,omitempty"`
	// OccurredAt is the artifact's domain occurrence time when known.
	OccurredAt *time.Time `json:"occurred_at,omitempty"`
	// CreatedAt is the artifact creation time when known.
	CreatedAt *time.Time `json:"created_at,omitempty"`
	// UpdatedAt is the artifact update time when known.
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	// Resources contains stack and service identities associated with the artifact.
	Resources []Resource `json:"resources,omitempty"`
}

// ArtifactListFilter selects a stable page of artifacts.
type ArtifactListFilter struct {
	// Limit bounds returned artifacts; values outside the supported range use the default.
	Limit int
	// Cursor continues a previous newest-first page.
	Cursor string
}

// ArtifactSearchFilter selects compact artifacts for assistant project-history lookup.
type ArtifactSearchFilter struct {
	// Query performs lexical matching over artifact metadata and the source chat title.
	Query string
	// Types selects exact artifact kinds.
	Types []string
	// Stack selects an exact associated stack.
	Stack string
	// Service selects an exact associated service.
	Service string
	// From selects artifacts at or after this time.
	From *time.Time
	// To selects artifacts before this time.
	To *time.Time
	// Limit bounds the result count.
	Limit int
}

// ArtifactPage is one stable cursor page of artifacts.
type ArtifactPage struct {
	// Artifacts contains catalog entries in newest-first order.
	Artifacts []ArtifactItem `json:"artifacts"`
	// NextCursor continues after the last returned artifact when more exist.
	NextCursor string `json:"next_cursor,omitempty"`
}
