package rag

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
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
	embedder     Embedder
	modelName    string
	endpointHash string
	index        *Index
	repository   EmbeddingRepository
	observer     Observer
	documents    *ServiceDocumentBuilder
	validator    *embeddingValidator
}

type stackEmbeddingPlan struct {
	entries          []Embedding
	inputs           []string
	positions        []int
	reused           int
	reusedDimensions int
	removed          int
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

// Handle incrementally updates one stack's embedding cache after ServiceCatalogUpdated events.
func (s *IndexSubscriber) Handle(ctx context.Context, event events.Envelope) error {
	updated, ok := event.Event.(*events.ServiceCatalogUpdated)
	if !ok {
		return nil
	}
	stack := strings.TrimSpace(updated.StackName)
	if stack == "" {
		return fmt.Errorf("update RAG embeddings: service catalog stack name is required")
	}

	startedAt := time.Now()
	services, readErr := s.store.ReadAll(ctx)
	if readErr != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		return readErr
	}

	entries, readErr := s.repository.ReadAll(ctx)
	if readErr != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		return fmt.Errorf("read RAG embedding cache: %w", readErr)
	}

	targetServices := servicesForStack(services, stack)
	plan := s.prepareStackSnapshot(targetServices, entries, stack)
	if err := s.generateEmbeddings(ctx, stack, targetServices, &plan); err != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		return err
	}

	generated := len(plan.inputs)
	s.observer.RecordEmbeddingDocuments(embeddingDocumentActionGenerated, generated)
	s.observer.RecordEmbeddingDocuments(embeddingDocumentActionReused, plan.reused)

	if err := s.repository.ReplaceStack(ctx, stack, plan.entries); err != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		slog.ErrorContext(
			ctx,
			"[assistant-rag] failed to persist stack embedding cache",
			slog.String("stack", stack),
			slog.Any("err", err),
		)
		return fmt.Errorf("persist RAG embedding cache for stack %s: %w", stack, err)
	}

	globalEntries, readErr := s.repository.ReadAll(ctx)
	if readErr != nil {
		s.recordRebuild("error", 0, startedAt, time.Time{})
		return fmt.Errorf("read updated RAG embedding cache: %w", readErr)
	}

	mode, indexSize, indexUpdatedAt, metricStatus := s.replaceGlobalIndex(services, globalEntries)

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
	services []model.Info,
	entries []Embedding,
	stack string,
) stackEmbeddingPlan {
	current := make(map[string]struct{}, len(services))
	for _, serviceInfo := range services {
		current[serviceKey(serviceInfo.Stack, serviceInfo.Name)] = struct{}{}
	}

	cached := make(map[string]Embedding)
	duplicates := make(map[string]struct{})
	removed := 0
	for _, entry := range entries {
		if entry.Stack != stack {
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
		entries:   make([]Embedding, len(services)),
		inputs:    make([]string, 0, len(services)),
		positions: make([]int, 0, len(services)),
		removed:   removed,
	}
	for idx, serviceInfo := range services {
		document := s.documents.Build(serviceInfo)
		key := serviceKey(serviceInfo.Stack, serviceInfo.Name)
		entry, exists := cached[key]
		_, duplicate := duplicates[key]
		if exists && !duplicate && s.validator.invalidEntryReason(
			serviceInfo,
			s.documents.Hash(document),
			entry,
			plan.reusedDimensions,
		) == "" {
			plan.entries[idx] = entry
			plan.reused++
			if plan.reusedDimensions == 0 {
				plan.reusedDimensions = entry.Dimensions
			}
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
	services []model.Info,
	plan *stackEmbeddingPlan,
) error {
	generated := len(plan.inputs)
	if generated == 0 {
		return nil
	}

	embeddings, _, err := s.embedder.Embed(ctx, s.modelName, plan.inputs)
	if err != nil {
		slog.WarnContext(
			ctx,
			"[assistant-rag] failed to update stack embeddings",
			slog.String("stack", stack),
			slog.Any("err", err),
		)
		return fmt.Errorf("build RAG embeddings for stack %s: %w", stack, err)
	}

	dimensions, err := validateEmbeddings(generated, embeddings)
	if err != nil {
		return fmt.Errorf("validate RAG embeddings for stack %s: %w", stack, err)
	}
	if plan.reusedDimensions != 0 && dimensions != plan.reusedDimensions {
		return fmt.Errorf(
			"validate RAG embeddings for stack %s: generated dimensions %d do not match cached dimensions %d",
			stack,
			dimensions,
			plan.reusedDimensions,
		)
	}

	updatedAt := time.Now().UTC()
	for idx, position := range plan.positions {
		serviceInfo := services[position]
		plan.entries[position] = Embedding{
			Stack: serviceInfo.Stack, Service: serviceInfo.Name, EmbeddingModel: s.modelName,
			EndpointHash:    s.endpointHash,
			DocumentVersion: ServiceDocumentVersion, DocumentHash: s.documents.Hash(plan.inputs[idx]),
			Dimensions: dimensions, Vector: embeddings[idx], UpdatedAt: updatedAt,
		}
	}

	return nil
}

func (s *IndexSubscriber) replaceGlobalIndex(
	services []model.Info,
	entries []Embedding,
) (string, int, time.Time, string) {
	if len(services) == 0 {
		s.index.Clear()
		return indexUpdateModeSemantic, 0, time.Time{}, "empty"
	}

	validated := s.validator.validateSnapshot(services, entries)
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

func servicesForStack(services []model.Info, stack string) []model.Info {
	result := make([]model.Info, 0)
	for _, serviceInfo := range services {
		if serviceInfo.Stack == stack {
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
