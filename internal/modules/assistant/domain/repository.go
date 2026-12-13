//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=$GOFILE -destination=mock_repository.go -package=domain

package domain

import (
	"context"
	"time"
)

// ConversationStorage caches recent conversations in memory.
type ConversationStorage interface {
	// Get returns conversation by conversation id.
	Get(id string) (Conversation, bool)
	// Replace stores a snapshot of the latest turns and refreshes the cache TTL.
	Replace(id string, readOnly bool, turns []Turn)
}

// ConversationHistoryRepository persists complete assistant chats independently from the in-memory context cache.
type ConversationHistoryRepository interface {
	// ReadUsage groups stored token totals by the UTC creation dates of chats.
	ReadUsage(ctx context.Context, from, to time.Time, interval UsageInterval) ([]UsageBucket, error)
	// ReadChats returns persisted chat metadata ordered by latest update first.
	ReadChats(ctx context.Context) ([]ChatSummary, error)
	// ReadChatMetadata reads a single chat without loading its turns.
	ReadChatMetadata(ctx context.Context, id string) (Chat, bool, error)
	// ReadChat returns a persisted chat by conversation ID.
	ReadChat(ctx context.Context, id string) (Chat, bool, error)
	// MarkRead clears unread if sequence identifies the latest assistant reply.
	MarkRead(ctx context.Context, id string, sequence int) error
	// MarkIncidentInvestigation marks an existing chat as containing an incident investigation.
	MarkIncidentInvestigation(ctx context.Context, id string) error
	// UpdateTitle changes only the title of an existing chat and reports whether it exists.
	UpdateTitle(ctx context.Context, id, title string) (bool, error)
	// SaveTurns appends turns and accumulates model token usage atomically. Turns may be omitted.
	// Creation options are recorded only when the chat is first inserted.
	// On success it returns the last appended turn sequence, or -1 when no turns were appended.
	SaveTurns(ctx context.Context, id string, options SaveOptions, usage TokenUsage, turns ...Turn) (int, error)
}

// ArtifactRepository reads the durable assistant artifact catalog.
type ArtifactRepository interface {
	// List returns a stable newest-first artifact page.
	List(ctx context.Context, filter ArtifactListFilter) (ArtifactPage, error)
	// Search returns compact matching artifacts ordered newest first.
	Search(ctx context.Context, filter ArtifactSearchFilter) ([]ArtifactItem, error)
}

// PostmortemRepository stores and queries postmortems.
type PostmortemRepository interface {
	// Upsert creates or replaces the postmortem for its source chat and returns the persisted record.
	Upsert(ctx context.Context, postmortem Postmortem) (Postmortem, error)
	// Get returns one postmortem by ID.
	Get(ctx context.Context, id string) (Postmortem, bool, error)
	// Search returns compact matching records ordered newest first.
	Search(ctx context.Context, filter PostmortemSearchFilter) ([]PostmortemSummary, error)
}

// EmbeddingRepository persists complete RAG embedding snapshots.
type EmbeddingRepository interface {
	// ReadAll returns all persisted embedding cache entries.
	ReadAll(ctx context.Context) ([]Embedding, error)
	// ReadMetadata returns the active embedding space, or a zero value for legacy caches.
	ReadMetadata(ctx context.Context) (EmbeddingMetadata, error)
	// Replace atomically replaces the complete embedding cache snapshot.
	Replace(ctx context.Context, embeddings []Embedding) error
	// ReplaceSnapshot atomically replaces the full cache and its embedding-space metadata.
	ReplaceSnapshot(ctx context.Context, embeddings []Embedding, metadata EmbeddingMetadata) error
	// ReplaceStack atomically replaces one stack's snapshot and its active embedding metadata.
	ReplaceStack(ctx context.Context, stack string, embeddings []Embedding, metadata EmbeddingMetadata) error
}
