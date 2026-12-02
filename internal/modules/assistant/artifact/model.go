// Package artifact provides the neutral read model for durable assistant artifacts.
package artifact

import "time"

// Item is one compact artifact catalog entry.
type Item struct {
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
}

// ListFilter selects a stable page of artifacts.
type ListFilter struct {
	// Limit bounds returned artifacts; values outside the supported range use the default.
	Limit int
	// Cursor continues a previous newest-first page.
	Cursor string
}

// Page is one stable cursor page of artifacts.
type Page struct {
	// Artifacts contains catalog entries in newest-first order.
	Artifacts []Item `json:"artifacts"`
	// NextCursor continues after the last returned artifact when more exist.
	NextCursor string `json:"next_cursor,omitempty"`
}
