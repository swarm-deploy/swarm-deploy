package rag

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

const (
	embeddingDocumentActionGenerated = "generated"
	embeddingDocumentActionReused    = "reused"
	indexUpdateModeSemantic          = "semantic"
	indexUpdateModeLexicalFallback   = "lexical_fallback"
)

// IndexSubscriber updates the embeddings cache and index on ServiceCatalogUpdated events.
type IndexSubscriber struct {
	store        ServiceStore
	embedder     domain.Embedder
	modelName    string
	endpointHash string
	index        *Index
	repository   domain.EmbeddingRepository
	observer     Observer
	documents    *ServiceDocumentBuilder
	validator    *embeddingValidator
	reconcile    atomic.Bool
}

type stackEmbeddingPlan struct {
	entries    []domain.Embedding
	inputs     []string
	positions  []int
	reused     int
	dimensions int
	removed    int
}

// NewIndexSubscriber creates a ServiceCatalogUpdated subscriber for RAG index updates.
func NewIndexSubscriber(
	store ServiceStore,
	embedder domain.Embedder,
	modelName string,
	endpoint string,
	index *Index,
	repository domain.EmbeddingRepository,
	observer Observer,
) *IndexSubscriber {
	if index == nil {
		index = NewIndex()
	}
	documents := NewServiceDocumentBuilder()
	modelName = strings.TrimSpace(modelName)
	endpointHash := embeddingEndpointHash(endpoint)

	return &IndexSubscriber{
		store:        store,
		embedder:     embedder,
		modelName:    modelName,
		endpointHash: endpointHash,
		index:        index,
		repository:   repository,
		observer:     observer,
		documents:    documents,
		validator:    newEmbeddingValidator(modelName, endpointHash, documents),
	}
}

// Name returns subscriber identifier.
func (*IndexSubscriber) Name() string {
	return "assistant-rag-index"
}

// ReconcileOnNextUpdate repairs changes missed across stacks while storage was offline.
// The provider is only called on a catalog event. Failed rebuilds keep the request pending.
func (s *IndexSubscriber) ReconcileOnNextUpdate() { s.reconcile.Store(true) }

// Handle refreshes one stack, or the full catalog when StackName is empty.
func (s *IndexSubscriber) Handle(ctx context.Context, event events.Envelope) error {
	updated, ok := event.Event.(*events.ServiceCatalogUpdated)
	if !ok || s.modelName == "" {
		return nil
	}
	stack := strings.TrimSpace(updated.StackName)
	if s.reconcile.Load() {
		stack = ""
	}
	return s.update(ctx, stack)
}

func (s *IndexSubscriber) update(ctx context.Context, stack string) error {
	startedAt := time.Now()
	services, readErr := s.store.List(ctx, servicedomain.ListFilter{})
	if readErr != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		return readErr
	}

	entries, readErr := s.repository.ReadAll(ctx)
	if readErr != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		return fmt.Errorf("read RAG embedding cache: %w", readErr)
	}

	metadata, readErr := s.repository.ReadMetadata(ctx)
	if readErr != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		return fmt.Errorf("read RAG embedding metadata: %w", readErr)
	}
	dimensions := s.validator.expectedDimensions(metadata, services, entries)
	targetServices := servicesForStack(services, stack)
	plan := s.prepareStackSnapshot(targetServices, entries, stack, dimensions)
	generated, err := s.generateEmbeddings(ctx, stack, targetServices, &plan)
	if err == nil || generated > 0 {
		s.observer.RecordEmbeddingDocuments(embeddingDocumentActionGenerated, generated)
	}
	if err != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		return err
	}

	s.observer.RecordEmbeddingDocuments(embeddingDocumentActionReused, plan.reused)

	nextMetadata := domain.EmbeddingMetadata{
		EmbeddingModel: s.modelName, EndpointHash: s.endpointHash,
		DocumentVersion: domain.ServiceDocumentVersion, Dimensions: plan.dimensions,
	}
	metadataChanged := nextMetadata.Dimensions > 0 && nextMetadata != metadata
	if generated > 0 || plan.removed > 0 || metadataChanged {
		if stack == "" {
			err = s.repository.ReplaceSnapshot(ctx, plan.entries, nextMetadata)
		} else {
			err = s.repository.ReplaceStack(ctx, stack, plan.entries, nextMetadata)
		}
		if err != nil {
			s.recordRebuild("error", 0, startedAt, time.Time{})
			slog.ErrorContext(ctx, "[assistant-rag] failed to persist stack embedding cache",
				slog.String("stack", stack), slog.Any("err", err))
			return fmt.Errorf("persist RAG embedding cache for stack %s: %w", stack, err)
		}
		entries, readErr = s.repository.ReadAll(ctx)
		if readErr != nil {
			s.recordRebuild("error", 0, startedAt, time.Time{})
			return fmt.Errorf("read updated RAG embedding cache: %w", readErr)
		}
	}

	mode, indexSize, indexUpdatedAt, metricStatus := s.replaceGlobalIndex(services, entries, plan.dimensions)
	if stack == "" && mode == indexUpdateModeSemantic {
		s.reconcile.Store(false)
	}

	slog.InfoContext(
		ctx,
		"[assistant-rag] updated stack embeddings",
		slog.String("stack", stack),
		slog.Int("services", len(targetServices)),
		slog.Int("generated", generated),
		slog.Int("reused", plan.reused),
		slog.Int("removed", plan.removed),
		slog.Int("index_size", indexSize),
		slog.String("mode", mode),
		slog.Duration("duration", time.Since(startedAt)),
	)
	s.recordRebuild(metricStatus, indexSize, startedAt, indexUpdatedAt)

	return nil
}

func (s *IndexSubscriber) prepareStackSnapshot(
	services []servicedomain.Info,
	entries []domain.Embedding,
	stack string,
	dimensions int,
) stackEmbeddingPlan {
	current := make(map[string]struct{}, len(services))
	for _, serviceInfo := range services {
		current[serviceKey(serviceInfo.Stack, serviceInfo.Name)] = struct{}{}
	}

	cached := make(map[string]domain.Embedding)
	duplicates := make(map[string]struct{})
	removed := 0
	for _, entry := range entries {
		if stack != "" && entry.Stack != stack {
			continue
		}
		key := serviceKey(entry.Stack, entry.Service)
		if _, exists := cached[key]; exists {
			duplicates[key] = struct{}{}
		}
		cached[key] = entry
		if _, exists := current[key]; !exists {
			removed++
		}
	}

	plan := stackEmbeddingPlan{
		entries:    make([]domain.Embedding, len(services)),
		inputs:     make([]string, 0, len(services)),
		positions:  make([]int, 0, len(services)),
		removed:    removed,
		dimensions: dimensions,
	}
	for idx, serviceInfo := range services {
		document := s.documents.Build(serviceInfo)
		key := serviceKey(serviceInfo.Stack, serviceInfo.Name)
		entry, exists := cached[key]
		_, duplicate := duplicates[key]
		if dimensions > 0 && exists && !duplicate && s.validator.invalidEntryReason(
			serviceInfo,
			s.documents.Hash(document),
			entry,
			plan.dimensions,
		) == "" {
			plan.entries[idx] = entry
			plan.reused++
			continue
		}
		plan.inputs = append(plan.inputs, document)
		plan.positions = append(plan.positions, idx)
	}

	return plan
}

func (s *IndexSubscriber) generateEmbeddings(
	ctx context.Context,
	stack string,
	services []servicedomain.Info,
	plan *stackEmbeddingPlan,
) (int, error) {
	if len(plan.inputs) == 0 {
		return 0, nil
	}
	dimensions, err := s.generateBatch(ctx, stack, services, plan.entries, plan.inputs, plan.positions)
	if err != nil {
		return 0, err
	}
	generated := len(plan.inputs)
	if plan.dimensions != 0 && dimensions != plan.dimensions && plan.reused > 0 {
		// Keep the fresh vectors and regenerate only entries reused from the old space.
		inputs := make([]string, 0, plan.reused)
		positions := make([]int, 0, plan.reused)
		for idx, entry := range plan.entries {
			if entry.Dimensions != dimensions {
				inputs = append(inputs, s.documents.Build(services[idx]))
				positions = append(positions, idx)
			}
		}
		replacementDimensions, batchErr := s.generateBatch(ctx, stack, services, plan.entries, inputs, positions)
		if batchErr != nil {
			return generated, batchErr
		}
		generated += len(inputs)
		if replacementDimensions != dimensions {
			return generated, fmt.Errorf(
				"embedding provider changed dimensions between batches: got %d, expected %d",
				replacementDimensions, dimensions,
			)
		}
		plan.reused = 0
	}
	plan.dimensions = dimensions
	return generated, nil
}

func (s *IndexSubscriber) generateBatch(
	ctx context.Context, stack string, services []servicedomain.Info, entries []domain.Embedding,
	inputs []string, positions []int,
) (int, error) {
	embeddings, _, err := s.embedder.Embed(ctx, s.modelName, inputs)
	if err != nil {
		slog.WarnContext(ctx, "[assistant-rag] failed to update stack embeddings",
			slog.String("stack", stack), slog.Any("err", err))
		return 0, fmt.Errorf("build RAG embeddings for stack %s: %w", stack, err)
	}
	dimensions, err := validateEmbeddings(len(inputs), embeddings)
	if err != nil {
		return 0, fmt.Errorf("validate RAG embeddings for stack %s: %w", stack, err)
	}
	updatedAt := time.Now().UTC()
	for idx, position := range positions {
		serviceInfo := services[position]
		entries[position] = domain.Embedding{
			Stack: serviceInfo.Stack, Service: serviceInfo.Name, EmbeddingModel: s.modelName,
			EndpointHash:    s.endpointHash,
			DocumentVersion: domain.ServiceDocumentVersion, DocumentHash: s.documents.Hash(inputs[idx]),
			Dimensions: dimensions, Vector: embeddings[idx], UpdatedAt: updatedAt,
		}
	}
	return dimensions, nil
}

func (s *IndexSubscriber) replaceGlobalIndex(
	services []servicedomain.Info,
	entries []domain.Embedding,
	dimensions int,
) (string, int, time.Time, string) {
	if len(services) == 0 {
		s.index.Clear()
		return indexUpdateModeSemantic, 0, time.Time{}, "empty"
	}

	validated := s.validator.validateSnapshot(services, entries, dimensions)
	if validated.status != cacheValidationSuccess {
		s.index.Clear()
		return indexUpdateModeLexicalFallback, 0, time.Time{}, string(cacheValidationSuccess)
	}
	if err := s.index.ReplaceAt(services, validated.vectors, validated.updatedAt); err != nil {
		s.index.Clear()
		return indexUpdateModeLexicalFallback, 0, time.Time{}, string(cacheValidationSuccess)
	}

	return indexUpdateModeSemantic, len(services), validated.updatedAt, string(cacheValidationSuccess)
}

func servicesForStack(services []servicedomain.Info, stack string) []servicedomain.Info {
	result := make([]servicedomain.Info, 0)
	for _, serviceInfo := range services {
		if stack == "" || serviceInfo.Stack == stack {
			result = append(result, serviceInfo)
		}
	}
	return result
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
