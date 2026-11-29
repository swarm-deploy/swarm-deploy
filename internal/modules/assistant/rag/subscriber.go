package rag

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

// IndexSubscriber updates the embeddings cache and index on ServiceCatalogUpdated events.
type IndexSubscriber struct {
	store        ServiceStore
	embedder     Embedder
	modelName    string
	endpointHash string
	index        *Index
	repository   EmbeddingRepository
	observer     Observer
	documents    *ServiceDocumentBuilder
}

// NewIndexSubscriber creates a ServiceCatalogUpdated subscriber for RAG index updates.
func NewIndexSubscriber(
	store ServiceStore,
	embedder Embedder,
	modelName string,
	endpoint string,
	index *Index,
	repository EmbeddingRepository,
	observer Observer,
) *IndexSubscriber {
	if index == nil {
		index = NewIndex()
	}

	return &IndexSubscriber{
		store:        store,
		embedder:     embedder,
		modelName:    strings.TrimSpace(modelName),
		endpointHash: embeddingEndpointHash(endpoint),
		index:        index,
		repository:   repository,
		observer:     observer,
		documents:    NewServiceDocumentBuilder(),
	}
}

// Name returns subscriber identifier.
func (*IndexSubscriber) Name() string {
	return "assistant-rag-index"
}

// Handle rebuilds the embedding cache and index after ServiceCatalogUpdated events.
func (s *IndexSubscriber) Handle(ctx context.Context, event events.Envelope) error {
	if _, ok := event.Event.(*events.ServiceCatalogUpdated); !ok {
		return nil
	}

	startedAt := time.Now()
	services, readErr := s.store.ReadAll(ctx)
	if readErr != nil {
		return readErr
	}
	if len(services) == 0 {
		if err := s.repository.Replace(ctx, nil); err != nil {
			s.recordRebuild("error", 0, startedAt, time.Time{})
			slog.ErrorContext(ctx, "[assistant-rag] failed to clear embedding cache", slog.Any("err", err))
			return fmt.Errorf("clear RAG embedding cache: %w", err)
		}
		s.index.Clear()
		slog.InfoContext(ctx, "[assistant-rag] cleared index after service catalog update: no services")
		s.recordRebuild("empty", 0, startedAt, time.Time{})
		return nil
	}

	documents := make([]string, 0, len(services))
	for _, serviceInfo := range services {
		documents = append(documents, s.documents.Build(serviceInfo))
	}

	embeddings, _, err := s.embedder.Embed(ctx, s.modelName, documents)
	if err != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		slog.WarnContext(ctx, "[assistant-rag] failed to rebuild index embeddings", slog.Any("err", err))
		return fmt.Errorf("build rag embeddings: %w", err)
	}

	dimensions, validationErr := validateEmbeddings(len(services), embeddings)
	if validationErr != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		slog.WarnContext(ctx, "[assistant-rag] invalid rebuilt embeddings", slog.Any("err", validationErr))
		return fmt.Errorf("validate RAG embeddings: %w", validationErr)
	}

	updatedAt := time.Now().UTC()
	cacheEntries := make([]Embedding, 0, len(services))
	for idx, serviceInfo := range services {
		cacheEntries = append(cacheEntries, Embedding{
			Stack: serviceInfo.Stack, Service: serviceInfo.Name, EmbeddingModel: s.modelName,
			EndpointHash:    s.endpointHash,
			DocumentVersion: ServiceDocumentVersion, DocumentHash: s.documents.Hash(documents[idx]),
			Dimensions: dimensions, Vector: embeddings[idx], UpdatedAt: updatedAt,
		})
	}
	if err = s.repository.Replace(ctx, cacheEntries); err != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		slog.ErrorContext(ctx, "[assistant-rag] failed to persist embedding cache", slog.Any("err", err))
		return fmt.Errorf("persist RAG embedding cache: %w", err)
	}
	if err = s.index.ReplaceAt(services, embeddings, updatedAt); err != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		slog.ErrorContext(ctx, "[assistant-rag] failed to replace index snapshot", slog.Any("err", err))
		return fmt.Errorf("update RAG index: %w", err)
	}

	slog.InfoContext(
		ctx,
		"[assistant-rag] rebuilt embeddings index",
		slog.Int("services", len(services)),
		slog.Duration("duration", time.Since(startedAt)),
	)
	s.recordRebuild("success", len(services), startedAt, updatedAt)

	return nil
}

func validateEmbeddings(expected int, embeddings [][]float64) (int, error) {
	if len(embeddings) != expected {
		return 0, fmt.Errorf("invalid embeddings size: got %d, expected %d", len(embeddings), expected)
	}

	dimensions := 0
	for idx, vector := range embeddings {
		if len(vector) == 0 {
			return 0, fmt.Errorf("empty embedding at index %d", idx)
		}
		if dimensions == 0 {
			dimensions = len(vector)
			continue
		}
		if len(vector) != dimensions {
			return 0, fmt.Errorf(
				"inconsistent embedding dimensions at index %d: got %d, expected %d",
				idx, len(vector), dimensions,
			)
		}
	}

	return dimensions, nil
}

func (s *IndexSubscriber) recordRebuild(status string, size int, startedAt time.Time, updatedAt time.Time) {
	s.observer.RecordIndexRebuild(status, size, time.Since(startedAt), updatedAt)
}
