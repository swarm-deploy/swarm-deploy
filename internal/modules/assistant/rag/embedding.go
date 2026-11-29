package rag

import "time"

const (
	// ServiceDocumentVersion identifies the indexed service document format.
	ServiceDocumentVersion = 1
)

// Embedding is one persisted service embedding cache entry.
type Embedding struct {
	// Stack is the service stack name.
	Stack string
	// Service is the service name inside the stack.
	Service string
	// EmbeddingModel is the provider model that produced Vector.
	EmbeddingModel string
	// DocumentVersion is the indexed service document format version.
	DocumentVersion int
	// DocumentHash is the SHA-256 hash of the exact embedded document text.
	DocumentHash string
	// Dimensions is the number of values in Vector.
	Dimensions int
	// Vector is the embedding vector.
	Vector []float64
	// UpdatedAt is the successful snapshot build time.
	UpdatedAt time.Time
}
