package rag

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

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
	// EndpointHash identifies the normalized provider endpoint without storing its URL.
	EndpointHash string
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

func embeddingEndpointHash(endpoint string) string {
	normalized := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	digest := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(digest[:])
}
