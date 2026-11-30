package rag

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"go.uber.org/mock/gomock"
)

func TestIndexSubscriberDimensionTransitionSurvivesRestart(t *testing.T) {
	api := model.Info{Stack: "app", Name: "api"}
	added := model.Info{Stack: "app", Name: "new"}
	worker := model.Info{Stack: "jobs", Name: "worker"}
	services := []model.Info{api, added, worker}
	directory := t.TempDir()
	db, err := storage.OpenSQLite(t.Context(), directory)
	require.NoError(t, err)
	repository := NewSQLRepository(db)
	t.Cleanup(func() { _ = db.Close() })
	seed := []Embedding{
		validEmbedding(api, "model", []float64{1, 0}, time.Now().UTC()),
		validEmbedding(worker, "model", []float64{0, 1}, time.Now().UTC()),
	}
	require.NoError(t, repository.Replace(t.Context(), seed))
	ctrl := gomock.NewController(t)
	embedder := NewMockEmbedder(ctrl)
	documents := NewServiceDocumentBuilder()
	gomock.InOrder(
		embedder.EXPECT().Embed(gomock.Any(), "model", []string{documents.Build(added)}).
			Return([][]float64{{0, 0, 1}}, conversation.TokenUsage{}, nil),
		embedder.EXPECT().Embed(gomock.Any(), "model", []string{documents.Build(api)}).
			Return([][]float64{{1, 0, 0}}, conversation.TokenUsage{}, nil),
	)
	observer := NewMockObserver(ctrl)
	expectDocumentMetrics(observer, 2, 0)
	observer.EXPECT().RecordIndexRebuild("success", 0, gomock.Any(), time.Time{})
	index := NewIndex()
	subscriber := NewIndexSubscriber(serviceStore(t, services), embedder, "model", testEmbeddingEndpoint,
		index, repository, observer)
	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))
	entries := readEmbeddings(t, repository)
	assert.Equal(t, []float64{0, 0, 1}, embeddingFor(t, entries, "app", "new").Vector)
	assert.Equal(t, seed[1], embeddingFor(t, entries, "jobs", "worker"))
	metadata, err := repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 3, metadata.Dimensions)
	assert.Empty(t, index.get().services)

	// Reopen SQLite as a new process would. Restoration must not invoke Embed.
	require.NoError(t, db.Close())
	reopenedDB, err := storage.OpenSQLite(t.Context(), directory)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopenedDB.Close()) })
	reopened := NewSQLRepository(reopenedDB)
	index = NewIndex()
	require.NoError(t, NewIndexRestorer(serviceStore(t, services), reopened, "model", testEmbeddingEndpoint,
		index, metrics.NopAssistant{}).Restore(t.Context()))
	assert.Empty(t, index.get().services)
	subscriber = NewIndexSubscriber(serviceStore(t, services), embedder, "model", testEmbeddingEndpoint,
		index, reopened, metrics.NopAssistant{})
	// Repeated events for the already updated stack must not pay for more embeddings.
	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))
	assert.Empty(t, index.get().services)
	embedder.EXPECT().Embed(gomock.Any(), "model", []string{documents.Build(worker)}).
		Return([][]float64{{0, 1, 0}}, conversation.TokenUsage{}, nil)
	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("jobs")))
	assert.Equal(t, services, index.get().services)
	for _, vector := range index.get().embeddings {
		assert.Len(t, vector, 3)
	}
	restored := NewIndex()
	require.NoError(t, NewIndexRestorer(serviceStore(t, services), reopened, "model", testEmbeddingEndpoint,
		restored, metrics.NopAssistant{}).Restore(t.Context()))
	assert.Equal(t, services, restored.get().services)
}

func TestIndexSubscriberRecoversAmbiguousLegacyDimensions(t *testing.T) {
	api := model.Info{Stack: "app", Name: "api"}
	worker := model.Info{Stack: "jobs", Name: "worker"}
	services := []model.Info{api, worker}
	repository, _ := newSQLRepository(t)
	seed := []Embedding{
		validEmbedding(api, "model", []float64{1, 0}, time.Now().UTC()),
		validEmbedding(worker, "model", []float64{0, 1, 0}, time.Now().UTC()),
	}
	require.NoError(t, repository.Replace(t.Context(), seed))
	index := NewIndex()
	require.NoError(t, NewIndexRestorer(serviceStore(t, services), repository, "model", testEmbeddingEndpoint,
		index, metrics.NopAssistant{}).Restore(t.Context()))
	assert.Empty(t, index.get().services)
	ctrl := gomock.NewController(t)
	embedder := NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", []string{NewServiceDocumentBuilder().Build(api)}).
		Return([][]float64{{1, 0, 0}}, conversation.TokenUsage{}, nil)
	subscriber := NewIndexSubscriber(serviceStore(t, services), embedder, "model", testEmbeddingEndpoint,
		index, repository, metrics.NopAssistant{})
	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))
	assert.Equal(t, services, index.get().services)
	assert.Equal(t, seed[1], embeddingFor(t, readEmbeddings(t, repository), "jobs", "worker"))
	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("jobs")))
}

func TestDimensionTransitionFailurePreservesSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name              string
		vectors           [][]float64
		err               error
		expectedGenerated int
	}{
		{name: "provider failure", err: assert.AnError, expectedGenerated: 1},
		{name: "dimensions change again", vectors: [][]float64{{1, 0, 0, 0}}, expectedGenerated: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := model.Info{Stack: "app", Name: "api"}
			added := model.Info{Stack: "app", Name: "new"}
			seed := validEmbedding(api, "model", []float64{1, 0}, time.Now().UTC())
			metadata := EmbeddingMetadata{EmbeddingModel: "model", EndpointHash: seed.EndpointHash,
				DocumentVersion: ServiceDocumentVersion, Dimensions: 2}
			repository, _ := newSQLRepository(t)
			require.NoError(t, repository.ReplaceStack(t.Context(), "app", []Embedding{seed}, metadata))
			index := NewIndex()
			require.NoError(t, index.Replace([]model.Info{api}, [][]float64{seed.Vector}))
			previous := index.get()
			ctrl := gomock.NewController(t)
			embedder := NewMockEmbedder(ctrl)
			builder := NewServiceDocumentBuilder()
			gomock.InOrder(
				embedder.EXPECT().Embed(gomock.Any(), "model", []string{builder.Build(added)}).
					Return([][]float64{{0, 0, 1}}, conversation.TokenUsage{}, nil),
				embedder.EXPECT().Embed(gomock.Any(), "model", []string{builder.Build(api)}).
					Return(tc.vectors, conversation.TokenUsage{}, tc.err),
			)
			observer := NewMockObserver(ctrl)
			observer.EXPECT().RecordEmbeddingDocuments(
				embeddingDocumentActionGenerated,
				tc.expectedGenerated,
			)
			observer.EXPECT().RecordIndexRebuild("error", 0, gomock.Any(), time.Time{})
			subscriber := NewIndexSubscriber(serviceStore(t, []model.Info{api, added}), embedder, "model",
				testEmbeddingEndpoint, index, repository, observer)
			require.Error(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))
			assert.Equal(t, previous, index.get())
			assert.Equal(t, []Embedding{seed}, readEmbeddings(t, repository))
			actualMetadata, err := repository.ReadMetadata(t.Context())
			require.NoError(t, err)
			assert.Equal(t, metadata, actualMetadata)
		})
	}
}

func TestEmbeddingMetadataIdentity(t *testing.T) {
	service := model.Info{Stack: "app", Name: "api"}
	entry := validEmbedding(service, "model", []float64{1, 0}, time.Now().UTC())
	metadata := EmbeddingMetadata{EmbeddingModel: "model", EndpointHash: entry.EndpointHash,
		DocumentVersion: ServiceDocumentVersion, Dimensions: 3}
	for _, tc := range []struct {
		name     string
		mutate   func(*EmbeddingMetadata)
		expected int
	}{
		{name: "current identity", mutate: func(*EmbeddingMetadata) {}, expected: 3},
		{name: "different model", mutate: func(m *EmbeddingMetadata) { m.EmbeddingModel = "other" }, expected: 2},
		{name: "different endpoint", mutate: func(m *EmbeddingMetadata) { m.EndpointHash = "other" }, expected: 2},
		{name: "different document version", mutate: func(m *EmbeddingMetadata) { m.DocumentVersion++ }, expected: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := metadata
			tc.mutate(&candidate)
			validator := newEmbeddingValidator("model", entry.EndpointHash, NewServiceDocumentBuilder())
			assert.Equal(t, tc.expected, validator.expectedDimensions(candidate, []model.Info{service}, []Embedding{entry}))
		})
	}
}

func TestIndexRestorerUsesPersistedDimensionsEvenForUniformOldEntries(t *testing.T) {
	service := model.Info{Stack: "app", Name: "api"}
	entry := validEmbedding(service, "model", []float64{1, 0}, time.Now().UTC())
	ctrl := gomock.NewController(t)
	repository := NewMockEmbeddingRepository(ctrl)
	repository.EXPECT().ReadAll(gomock.Any()).Return([]Embedding{entry}, nil)
	repository.EXPECT().ReadMetadata(gomock.Any()).Return(EmbeddingMetadata{
		EmbeddingModel: "model", EndpointHash: entry.EndpointHash, DocumentVersion: ServiceDocumentVersion, Dimensions: 3,
	}, nil)
	index := NewIndex()
	require.NoError(t, NewIndexRestorer(serviceStore(t, []model.Info{service}), repository, "model", testEmbeddingEndpoint,
		index, metrics.NopAssistant{}).Restore(t.Context()))
	assert.Empty(t, index.get().services)
}

func TestIndexSubscriberMetadataReadFailureDoesNotCallProvider(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := NewMockEmbeddingRepository(ctrl)
	repository.EXPECT().ReadAll(gomock.Any()).Return(nil, nil)
	repository.EXPECT().ReadMetadata(gomock.Any()).Return(EmbeddingMetadata{}, assert.AnError)
	subscriber := NewIndexSubscriber(serviceStore(t, []model.Info{{Stack: "app", Name: "api"}}),
		NewMockEmbedder(ctrl), "model", testEmbeddingEndpoint, NewIndex(), repository, metrics.NopAssistant{})
	require.ErrorIs(t, subscriber.Handle(context.Background(), serviceCatalogUpdatedEnvelope("app")), assert.AnError)
}
