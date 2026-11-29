package rag

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
)

const (
	restoreStatusSuccess    = "success"
	restoreStatusEmpty      = "empty"
	restoreStatusIncomplete = "incomplete"
	restoreStatusInvalid    = "invalid"
	restoreStatusError      = "error"
)

// IndexRestorer restores an in-memory semantic index from persisted embeddings.
type IndexRestorer struct {
	store        ServiceStore
	repository   EmbeddingRepository
	modelName    string
	endpointHash string
	index        *Index
	observer     Observer
	documents    *ServiceDocumentBuilder
}

// NewIndexRestorer creates a startup semantic index restorer.
func NewIndexRestorer(
	store ServiceStore,
	repository EmbeddingRepository,
	modelName string,
	endpoint string,
	index *Index,
	observer Observer,
) *IndexRestorer {
	return &IndexRestorer{
		store: store, repository: repository, modelName: strings.TrimSpace(modelName),
		endpointHash: embeddingEndpointHash(endpoint),
		index:        index, observer: observer, documents: NewServiceDocumentBuilder(),
	}
}

// Restore loads a fully valid cache snapshot without calling the embedding provider.
func (r *IndexRestorer) Restore(ctx context.Context) error {
	startedAt := time.Now()
	services, err := r.store.ReadAll(ctx)
	if err != nil {
		return r.restoreError(ctx, startedAt, 0, "catalog_read_error", err)
	}

	entries, err := r.repository.ReadAll(ctx)
	if err != nil {
		return r.restoreError(ctx, startedAt, 0, "cache_read_error", err)
	}
	if len(services) == 0 {
		r.index.Clear()
		r.recordRestore(restoreStatusEmpty, 0, startedAt, time.Time{})
		r.logRestore(ctx, restoreStatusEmpty, len(entries), "catalog_empty")
		return nil
	}

	vectors, updatedAt, status, reason := r.validateEntries(services, entries)
	if status != restoreStatusSuccess {
		return r.fallback(ctx, status, len(entries), startedAt, reason)
	}

	if err = r.index.ReplaceAt(services, vectors, updatedAt); err != nil {
		return r.fallback(ctx, restoreStatusInvalid, len(entries), startedAt, "invalid_index_snapshot")
	}

	r.recordRestore(restoreStatusSuccess, len(services), startedAt, updatedAt)
	r.logRestore(ctx, restoreStatusSuccess, len(services), "cache_valid")
	return nil
}

func (r *IndexRestorer) validateEntries(
	services []model.Info,
	entries []Embedding,
) ([][]float64, time.Time, string, string) {
	if len(entries) == 0 {
		return nil, time.Time{}, restoreStatusEmpty, "cache_empty"
	}

	byService := make(map[string]Embedding, len(entries))
	for _, entry := range entries {
		key := serviceKey(entry.Stack, entry.Service)
		if _, exists := byService[key]; exists {
			return nil, time.Time{}, restoreStatusInvalid, "duplicate_entry"
		}
		byService[key] = entry
	}

	vectors := make([][]float64, 0, len(services))
	dimensions := 0
	var updatedAt time.Time
	for _, serviceInfo := range services {
		entry, exists := byService[serviceKey(serviceInfo.Stack, serviceInfo.Name)]
		if !exists {
			return nil, time.Time{}, restoreStatusIncomplete, "missing_entry"
		}
		if reason := r.invalidEntryReason(serviceInfo, entry, dimensions); reason != "" {
			return nil, time.Time{}, restoreStatusInvalid, reason
		}
		if dimensions == 0 {
			dimensions = entry.Dimensions
		}
		if entry.UpdatedAt.After(updatedAt) {
			updatedAt = entry.UpdatedAt
		}
		vectors = append(vectors, entry.Vector)
	}

	return vectors, updatedAt, restoreStatusSuccess, "cache_valid"
}

func (r *IndexRestorer) invalidEntryReason(
	serviceInfo model.Info,
	entry Embedding,
	dimensions int,
) string {
	document := r.documents.Build(serviceInfo)
	switch {
	case entry.EmbeddingModel != r.modelName:
		return "embedding_model_mismatch"
	case entry.EndpointHash != r.endpointHash:
		return "embedding_endpoint_mismatch"
	case entry.DocumentVersion != ServiceDocumentVersion:
		return "document_version_mismatch"
	case entry.DocumentHash != r.documents.Hash(document):
		return "document_hash_mismatch"
	case len(entry.Vector) == 0:
		return "empty_vector"
	case entry.Dimensions != len(entry.Vector):
		return "entry_dimensions_mismatch"
	case dimensions != 0 && entry.Dimensions != dimensions:
		return "snapshot_dimensions_mismatch"
	default:
		return ""
	}
}

func (r *IndexRestorer) fallback(
	ctx context.Context,
	status string,
	size int,
	startedAt time.Time,
	reason string,
) error {
	r.index.Clear()
	r.recordRestore(status, 0, startedAt, time.Time{})
	r.logRestore(ctx, status, size, reason)
	return nil
}

func (r *IndexRestorer) restoreError(
	ctx context.Context,
	startedAt time.Time,
	size int,
	reason string,
	err error,
) error {
	r.index.Clear()
	r.recordRestore(restoreStatusError, 0, startedAt, time.Time{})
	r.logRestore(ctx, restoreStatusError, size, reason)
	return fmt.Errorf("restore RAG index: %s: %w", reason, err)
}

func (r *IndexRestorer) recordRestore(
	status string,
	size int,
	startedAt time.Time,
	updatedAt time.Time,
) {
	r.observer.RecordIndexRestore(status, size, time.Since(startedAt), updatedAt)
}

func (r *IndexRestorer) logRestore(ctx context.Context, status string, size int, reason string) {
	slog.InfoContext(
		ctx,
		"[assistant-rag] embedding cache restore",
		slog.String("status", status),
		slog.Int("size", size),
		slog.String("model", r.modelName),
		slog.String("reason", reason),
	)
}

func serviceKey(stack string, service string) string {
	return stack + "\x00" + service
}
