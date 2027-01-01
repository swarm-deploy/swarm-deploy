package rag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

// ErrCacheRead identifies a storage failure distinct from a primary catalog read error.
var ErrCacheRead = errors.New("read assistant embedding storage")

const (
	restoreStatusDisabled   = "disabled"
	restoreStatusSuccess    = "success"
	restoreStatusEmpty      = "empty"
	restoreStatusIncomplete = "incomplete"
	restoreStatusInvalid    = "invalid"
	restoreStatusError      = "error"
)

// IndexRestorer restores an in-memory semantic index from persisted embeddings.
type IndexRestorer struct {
	store      ServiceStore
	repository domain.EmbeddingRepository
	modelName  string
	index      *Index
	observer   Observer
	validator  *embeddingValidator
	stale      bool
}

// NewIndexRestorer creates a startup semantic index restorer.
func NewIndexRestorer(
	store ServiceStore,
	repository domain.EmbeddingRepository,
	modelName string,
	endpoint string,
	index *Index,
	observer Observer,
) *IndexRestorer {
	documents := NewServiceDocumentBuilder()
	modelName = strings.TrimSpace(modelName)
	endpointHash := embeddingEndpointHash(endpoint)
	return &IndexRestorer{
		store: store, repository: repository, modelName: modelName,
		index: index, observer: observer,
		validator: newEmbeddingValidator(modelName, endpointHash, documents),
	}
}

// NeedsReconciliation reports whether startup found stale or missing catalog entries.
func (r *IndexRestorer) NeedsReconciliation() bool { return r.stale }

// Restore loads a fully valid cache snapshot without calling the embedding provider.
func (r *IndexRestorer) Restore(ctx context.Context) error {
	r.stale = false
	startedAt := time.Now()
	if r.modelName == "" {
		r.index.Clear()
		r.recordRestore(restoreStatusDisabled, 0, startedAt, time.Time{})
		r.logRestore(ctx, restoreStatusDisabled, 0, "embeddings_disabled")
		return nil
	}
	services, err := r.store.List(ctx, servicedomain.ListFilter{})
	if err != nil {
		return r.restoreError(ctx, startedAt, 0, "catalog_read_error", err)
	}

	entries, err := r.repository.ReadAll(ctx)
	if err != nil {
		return r.restoreError(ctx, startedAt, 0, "cache_read_error", fmt.Errorf("%w: %w", ErrCacheRead, err))
	}
	r.stale = len(services) != len(entries)
	if len(services) == 0 {
		r.index.Clear()
		r.recordRestore(restoreStatusEmpty, 0, startedAt, time.Time{})
		r.logRestore(ctx, restoreStatusEmpty, len(entries), "catalog_empty")
		return nil
	}

	metadata, err := r.repository.ReadMetadata(ctx)
	if err != nil {
		return r.restoreError(ctx, startedAt, len(entries), "cache_metadata_read_error",
			fmt.Errorf("%w: %w", ErrCacheRead, err))
	}
	dimensions := r.validator.expectedDimensions(metadata, services, entries)
	validated := r.validator.validateSnapshot(services, entries, dimensions)
	if validated.status != cacheValidationSuccess {
		return r.fallback(ctx, string(validated.status), len(entries), startedAt, validated.reason)
	}

	if err = r.index.ReplaceAt(services, validated.vectors, validated.updatedAt); err != nil {
		return r.fallback(ctx, restoreStatusInvalid, len(entries), startedAt, "invalid_index_snapshot")
	}

	r.recordRestore(restoreStatusSuccess, len(services), startedAt, validated.updatedAt)
	r.logRestore(ctx, restoreStatusSuccess, len(services), "cache_valid")
	return nil
}

func (r *IndexRestorer) fallback(
	ctx context.Context,
	status string,
	size int,
	startedAt time.Time,
	reason string,
) error {
	r.index.Clear()
	r.stale = true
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
