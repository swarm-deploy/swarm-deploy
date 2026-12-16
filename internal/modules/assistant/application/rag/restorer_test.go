package rag

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

const testEmbeddingEndpoint = "https://embedding.example/v1"

func validEmbedding(serviceInfo servicedomain.Info, modelName string, vector []float64, updatedAt time.Time) domain.Embedding {
	builder := NewServiceDocumentBuilder()
	document := builder.Build(serviceInfo)
	return domain.Embedding{
		Stack: serviceInfo.Stack, Service: serviceInfo.Name, EmbeddingModel: modelName,
		EndpointHash:    embeddingEndpointHash(testEmbeddingEndpoint),
		DocumentVersion: domain.ServiceDocumentVersion, DocumentHash: builder.Hash(document),
		Dimensions: len(vector), Vector: vector, UpdatedAt: updatedAt,
	}
}

func TestIndexRestorerRestoresValidCacheAndSemanticRetrieval(t *testing.T) {
	services := []servicedomain.Info{
		{Stack: "app", Name: "api", Metadata: servicedomain.Metadata{Description: "public application API"}},
		{Stack: "app", Name: "db", Metadata: servicedomain.Metadata{Description: "database storage"}},
	}
	updatedAt := time.Date(2026, time.November, 30, 1, 2, 3, 0, time.UTC)
	entries := []domain.Embedding{
		validEmbedding(services[0], "model", []float64{0, 1}, updatedAt),
		validEmbedding(services[1], "model", []float64{1, 0}, updatedAt),
	}

	ctrl := gomock.NewController(t)
	repository := domain.NewMockEmbeddingRepository(ctrl)
	repository.EXPECT().ReadMetadata(gomock.Any()).Return(domain.EmbeddingMetadata{}, nil).AnyTimes()
	repository.EXPECT().ReadAll(gomock.Any()).Return(entries, nil)
	observer := NewMockObserver(ctrl)
	observer.EXPECT().RecordIndexRestore(restoreStatusSuccess, 2, gomock.Any(), updatedAt)
	index := NewIndex()

	restorer := NewIndexRestorer(serviceStore(t, services), repository, "model", testEmbeddingEndpoint, index, observer)
	require.NoError(t, restorer.Restore(t.Context()))
	assert.Equal(t, updatedAt, index.get().updatedAt)

	embedder := domain.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", []string{"database"}).
		Return([][]float64{{1, 0}}, domain.TokenUsage{}, nil)
	retriever := NewRetriever(serviceStore(t, services), embedder, "model", index, nil)
	selected := runPlan(t, retriever, "database")
	require.Len(t, selected, 2)
	assert.Equal(t, "db", selected[0].Name)
}

func TestIndexRestorerUsesLexicalFallbackForUnavailableOrInvalidCache(t *testing.T) {
	services := []servicedomain.Info{
		{Stack: "app", Name: "api", Metadata: servicedomain.Metadata{Description: "public application API"}},
		{Stack: "app", Name: "db", Metadata: servicedomain.Metadata{Description: "database storage"}},
	}
	now := time.Now().UTC()
	valid := []domain.Embedding{
		validEmbedding(services[0], "model", []float64{1, 0}, now),
		validEmbedding(services[1], "model", []float64{0, 1}, now),
	}

	testCases := []struct {
		name    string
		entries []domain.Embedding
		status  string
	}{
		{name: "empty", status: restoreStatusEmpty},
		{name: "incomplete", entries: valid[:1], status: restoreStatusIncomplete},
		{name: "different model", entries: mutateEntries(valid, func(entries []domain.Embedding) {
			entries[0].EmbeddingModel = "other-model"
		}), status: restoreStatusInvalid},
		{name: "different endpoint", entries: mutateEntries(valid, func(entries []domain.Embedding) {
			entries[0].EndpointHash = embeddingEndpointHash("https://other.example/v1")
		}), status: restoreStatusInvalid},
		{name: "legacy cache without endpoint", entries: mutateEntries(valid, func(entries []domain.Embedding) {
			entries[0].EndpointHash = ""
		}), status: restoreStatusInvalid},
		{name: "different document version", entries: mutateEntries(valid, func(entries []domain.Embedding) {
			entries[0].DocumentVersion++
		}), status: restoreStatusInvalid},
		{name: "changed document hash", entries: mutateEntries(valid, func(entries []domain.Embedding) {
			entries[0].DocumentHash = "changed"
		}), status: restoreStatusInvalid},
		{name: "empty vector", entries: mutateEntries(valid, func(entries []domain.Embedding) {
			entries[0].Vector = nil
		}), status: restoreStatusInvalid},
		{name: "entry dimensions mismatch", entries: mutateEntries(valid, func(entries []domain.Embedding) {
			entries[0].Dimensions = 3
		}), status: restoreStatusInvalid},
		{name: "snapshot dimensions mismatch", entries: mutateEntries(valid, func(entries []domain.Embedding) {
			entries[1].Vector = []float64{0, 1, 0}
			entries[1].Dimensions = 3
		}), status: restoreStatusInvalid},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repository := domain.NewMockEmbeddingRepository(ctrl)
			repository.EXPECT().ReadMetadata(gomock.Any()).Return(domain.EmbeddingMetadata{}, nil).AnyTimes()
			repository.EXPECT().ReadAll(gomock.Any()).Return(testCase.entries, nil)
			observer := NewMockObserver(ctrl)
			observer.EXPECT().RecordIndexRestore(testCase.status, 0, gomock.Any(), time.Time{})
			index := NewIndex()
			require.NoError(t, index.Replace(services, [][]float64{{1, 0}, {0, 1}}))

			restorer := NewIndexRestorer(serviceStore(t, services), repository, "model", testEmbeddingEndpoint, index, observer)
			require.NoError(t, restorer.Restore(t.Context()))
			assert.Empty(t, index.get().services)

			// No Embed expectation is registered: planning must stay lexical while the index is empty.
			embedder := domain.NewMockEmbedder(ctrl)
			retriever := NewRetriever(serviceStore(t, services), embedder, "model", index, nil)
			plan, _, err := retriever.Plan(t.Context(), "database")
			require.NoError(t, err)
			assert.Equal(t, RetrievalPlanBranchLexical, plan.Branch())
			selected, err := retriever.RetrieveLexical(plan)
			require.NoError(t, err)
			assert.Equal(t, "db", selected[0].Name)
		})
	}
}

func TestIndexRestorerIgnoresExtraCacheEntries(t *testing.T) {
	services := []servicedomain.Info{{Stack: "app", Name: "api"}}
	updatedAt := time.Now().UTC()
	entries := []domain.Embedding{
		validEmbedding(services[0], "model", []float64{1, 0}, updatedAt),
		validEmbedding(servicedomain.Info{Stack: "removed", Name: "worker"}, "other", []float64{1}, updatedAt),
	}

	ctrl := gomock.NewController(t)
	repository := domain.NewMockEmbeddingRepository(ctrl)
	repository.EXPECT().ReadMetadata(gomock.Any()).Return(domain.EmbeddingMetadata{}, nil).AnyTimes()
	repository.EXPECT().ReadAll(gomock.Any()).Return(entries, nil)
	observer := NewMockObserver(ctrl)
	observer.EXPECT().RecordIndexRestore(restoreStatusSuccess, 1, gomock.Any(), updatedAt)
	index := NewIndex()
	restorer := NewIndexRestorer(serviceStore(t, services), repository, "model", testEmbeddingEndpoint, index, observer)
	require.NoError(t, restorer.Restore(t.Context()))
	assert.Equal(t, services, index.get().services)
}

func TestIndexRestorerEmptyCatalogRestoresEmptyIndex(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := domain.NewMockEmbeddingRepository(ctrl)
	repository.EXPECT().ReadMetadata(gomock.Any()).Return(domain.EmbeddingMetadata{}, nil).AnyTimes()
	repository.EXPECT().ReadAll(gomock.Any()).Return([]domain.Embedding{{Stack: "old", Service: "api"}}, nil)
	observer := NewMockObserver(ctrl)
	observer.EXPECT().RecordIndexRestore(restoreStatusEmpty, 0, gomock.Any(), time.Time{})
	index := NewIndex()
	require.NoError(t, index.Replace([]servicedomain.Info{{Stack: "old", Name: "api"}}, [][]float64{{1}}))

	restorer := NewIndexRestorer(serviceStore(t, nil), repository, "model", testEmbeddingEndpoint, index, observer)
	require.NoError(t, restorer.Restore(t.Context()))
	assert.Empty(t, index.get().services)
}

func TestIndexRestorerReturnsInfrastructureErrors(t *testing.T) {
	services := []servicedomain.Info{{Stack: "app", Name: "api"}}
	ctrl := gomock.NewController(t)
	repository := domain.NewMockEmbeddingRepository(ctrl)
	repository.EXPECT().ReadMetadata(gomock.Any()).Return(domain.EmbeddingMetadata{}, nil).AnyTimes()
	repository.EXPECT().ReadAll(gomock.Any()).Return(nil, errors.New("database unavailable"))
	observer := NewMockObserver(ctrl)
	observer.EXPECT().RecordIndexRestore(restoreStatusError, 0, gomock.Any(), time.Time{})

	restorer := NewIndexRestorer(serviceStore(t, services), repository, "model", testEmbeddingEndpoint, NewIndex(), observer)
	err := restorer.Restore(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cache_read_error")
}

func TestServiceDocumentHashIgnoresUnindexedFields(t *testing.T) {
	builder := NewServiceDocumentBuilder()
	base := servicedomain.Info{
		Stack: "app", Name: "api", Image: "api:v1",
		Metadata: servicedomain.Metadata{Description: "public API"},
	}
	changed := base
	changed.Environment = map[string]string{"TOKEN": "secret"}
	changed.Spec = swarm.ServiceSpec{
		Image: "different", Replicas: 7, Labels: map[string]string{"sensitive": "value"},
		Secrets: []swarm.ServiceSecret{{SecretName: "database-password"}},
	}

	assert.Equal(t, builder.Build(base), builder.Build(changed))
	assert.Equal(t, builder.Hash(builder.Build(base)), builder.Hash(builder.Build(changed)))
}

func TestIndexRestorerAfterIncrementalUpdatesDoesNotEmbedAtStartup(t *testing.T) {
	services := []servicedomain.Info{
		{Stack: "app", Name: "api", Metadata: servicedomain.Metadata{Description: "public API"}},
		{Stack: "jobs", Name: "worker", Metadata: servicedomain.Metadata{Description: "background jobs"}},
	}
	repository := newMemoryEmbeddingRepository(t)
	ctrl := gomock.NewController(t)
	embedder := domain.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(1)).
		Return([][]float64{{1, 0}}, domain.TokenUsage{}, nil).
		Times(2)
	rebuildObserver := NewMockObserver(ctrl)
	for range 2 {
		rebuildObserver.EXPECT().RecordEmbeddingDocuments(embeddingDocumentActionGenerated, 1)
		rebuildObserver.EXPECT().RecordEmbeddingDocuments(embeddingDocumentActionReused, 0)
	}
	rebuildObserver.EXPECT().RecordIndexRebuild("success", 0, gomock.Any(), time.Time{})
	rebuildObserver.EXPECT().RecordIndexRebuild("success", 2, gomock.Any(), gomock.Any())
	rebuild := NewIndexSubscriber(
		serviceStore(t, services), embedder, "model", testEmbeddingEndpoint, NewIndex(), repository, rebuildObserver,
	)
	require.NoError(t, rebuild.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))
	require.NoError(t, rebuild.Handle(t.Context(), serviceCatalogUpdatedEnvelope("jobs")))

	// The embedder has no remaining expectation while a new index instance is restored.
	restoreObserver := NewMockObserver(ctrl)
	restoreObserver.EXPECT().RecordIndexRestore(restoreStatusSuccess, 2, gomock.Any(), gomock.Any())
	restored := NewIndex()
	restorer := NewIndexRestorer(serviceStore(t, services), repository, "model", testEmbeddingEndpoint, restored, restoreObserver)
	require.NoError(t, restorer.Restore(t.Context()))
	assert.Equal(t, services, restored.get().services)
}

func mutateEntries(entries []domain.Embedding, mutate func([]domain.Embedding)) []domain.Embedding {
	result := make([]domain.Embedding, len(entries))
	for idx, entry := range entries {
		result[idx] = entry
		result[idx].Vector = append([]float64(nil), entry.Vector...)
	}
	mutate(result)
	return result
}
