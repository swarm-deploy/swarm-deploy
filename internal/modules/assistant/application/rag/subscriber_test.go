package rag

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	webroute "github.com/swarm-deploy/webroute/api"
	"go.uber.org/mock/gomock"
)

func TestIndexSubscriberUpdatesOnlyChangedStackDocuments(t *testing.T) {
	oldUpdatedAt := time.Date(2026, time.November, 29, 20, 0, 0, 0, time.UTC)
	oldServices := []servicedomain.Info{
		{
			Stack: "app", Name: "api", Image: "example/api:v1",
			Metadata: servicedomain.Metadata{Type: "application", Description: "public API"},
		},
		{
			Stack: "app", Name: "db", Image: "postgres:16",
			Metadata: servicedomain.Metadata{Type: "database", Description: "old database"},
		},
		{
			Stack: "jobs", Name: "worker", Image: "example/worker:v1",
			Metadata: servicedomain.Metadata{Type: "application", Description: "background jobs"},
		},
	}
	services := append([]servicedomain.Info(nil), oldServices...)
	services[1].Description = "primary database"
	services[1].WebRoutes = []webroute.WebRoute{{From: webroute.Address{Address: "db.internal:5432"}}}

	repository := newMemoryEmbeddingRepository(t)
	seed := []domain.Embedding{
		validEmbedding(oldServices[0], "model", []float64{1, 0}, oldUpdatedAt),
		validEmbedding(oldServices[1], "model", []float64{0, 1}, oldUpdatedAt),
		validEmbedding(oldServices[2], "model", []float64{0.5, 0.5}, oldUpdatedAt),
	}
	require.NoError(t, repository.Replace(t.Context(), seed))

	ctrl := gomock.NewController(t)
	embedder := domain.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(1)).DoAndReturn(
		func(_ context.Context, _ string, inputs []string) ([][]float64, domain.TokenUsage, error) {
			require.Contains(t, inputs[0], "service=db")
			require.Contains(t, inputs[0], "description=primary database")
			require.NotContains(t, inputs[0], "service=api")
			require.NotContains(t, inputs[0], "service=worker")
			return [][]float64{{0.2, 0.8}}, domain.TokenUsage{}, nil
		})
	observer := NewMockObserver(ctrl)
	expectDocumentMetrics(observer, 1, 1)
	observer.EXPECT().RecordIndexRebuild("success", 3, gomock.Any(), gomock.Any())
	index := NewIndex()
	subscriber := NewIndexSubscriber(
		serviceStore(t, services), embedder, "model", testEmbeddingEndpoint, index, repository, observer,
	)

	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))

	actual := readEmbeddings(t, repository)
	assert.Equal(t, seed[0], embeddingFor(t, actual, "app", "api"), "unchanged entry must be reused exactly")
	assert.Equal(t, seed[2], embeddingFor(t, actual, "jobs", "worker"), "other stack must remain unchanged")
	updatedDB := embeddingFor(t, actual, "app", "db")
	assert.Equal(t, []float64{0.2, 0.8}, updatedDB.Vector)
	assert.True(t, updatedDB.UpdatedAt.After(oldUpdatedAt))
	assert.Equal(t, services, index.get().services)
	assert.Len(t, index.get().embeddings, 3)
}

func TestIndexSubscriberUnchangedAndRepeatedEventsDoNotEmbed(t *testing.T) {
	updatedAt := time.Date(2026, time.November, 29, 20, 0, 0, 0, time.UTC)
	indexed := servicedomain.Info{
		Stack: "app", Name: "api", Image: "example/api:v1",
		Metadata: servicedomain.Metadata{Description: "public API"},
	}
	current := indexed
	current.Environment = map[string]string{"TOKEN": "changed-but-not-indexed"}
	current.Spec = swarm.ServiceSpec{Image: "different", Replicas: 7}
	other := servicedomain.Info{Stack: "jobs", Name: "worker", Image: "worker:v1"}

	repository := newMemoryEmbeddingRepository(t)
	seed := []domain.Embedding{
		validEmbedding(indexed, "model", []float64{1, 0}, updatedAt),
		validEmbedding(other, "model", []float64{0, 1}, updatedAt),
	}
	require.NoError(t, repository.Replace(t.Context(), seed))

	ctrl := gomock.NewController(t)
	embedder := domain.NewMockEmbedder(ctrl)
	observer := NewMockObserver(ctrl)
	for range 2 {
		expectDocumentMetrics(observer, 0, 1)
		observer.EXPECT().RecordIndexRebuild("success", 2, gomock.Any(), updatedAt)
	}
	index := NewIndex()
	subscriber := NewIndexSubscriber(
		serviceStore(t, []servicedomain.Info{current, other}),
		embedder,
		"model",
		testEmbeddingEndpoint,
		index,
		repository,
		observer,
	)

	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))
	savedMetadata, err := repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Equal(t, domain.EmbeddingMetadata{EmbeddingModel: "model", EndpointHash: embeddingEndpointHash(testEmbeddingEndpoint),
		DocumentVersion: domain.ServiceDocumentVersion, Dimensions: 2}, savedMetadata)

	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))

	assert.Equal(t, seed, readEmbeddings(t, repository))
	assert.Equal(t, current.Environment, index.get().services[0].Environment)
	assert.Equal(t, current.Spec, index.get().services[0].Spec)
	assert.Equal(t, updatedAt, index.get().updatedAt, "cache reuse must preserve the last embedding time")
}

func TestIndexSubscriberEmbedsOnlyNewService(t *testing.T) {
	updatedAt := time.Date(2026, time.November, 29, 20, 0, 0, 0, time.UTC)
	api := servicedomain.Info{Stack: "app", Name: "api", Image: "api:v1"}
	worker := servicedomain.Info{Stack: "app", Name: "worker", Image: "worker:v1"}
	jobs := servicedomain.Info{Stack: "jobs", Name: "scheduler", Image: "scheduler:v1"}
	repository := newMemoryEmbeddingRepository(t)
	require.NoError(t, repository.Replace(t.Context(), []domain.Embedding{
		validEmbedding(api, "model", []float64{1, 0}, updatedAt),
		validEmbedding(jobs, "model", []float64{0, 1}, updatedAt),
	}))

	ctrl := gomock.NewController(t)
	embedder := domain.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(1)).DoAndReturn(
		func(_ context.Context, _ string, inputs []string) ([][]float64, domain.TokenUsage, error) {
			require.Contains(t, inputs[0], "service=worker")
			return [][]float64{{0.5, 0.5}}, domain.TokenUsage{}, nil
		})
	observer := NewMockObserver(ctrl)
	expectDocumentMetrics(observer, 1, 1)
	observer.EXPECT().RecordIndexRebuild("success", 3, gomock.Any(), gomock.Any())
	subscriber := NewIndexSubscriber(
		serviceStore(t, []servicedomain.Info{api, worker, jobs}),
		embedder,
		"model",
		testEmbeddingEndpoint,
		NewIndex(),
		repository,
		observer,
	)

	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))
	assert.Len(t, readEmbeddings(t, repository), 3)
}

func TestIndexSubscriberDeletesServicesWithoutEmbedding(t *testing.T) {
	updatedAt := time.Now().Add(-time.Hour).UTC()
	api := servicedomain.Info{Stack: "app", Name: "api"}
	db := servicedomain.Info{Stack: "app", Name: "db"}
	worker := servicedomain.Info{Stack: "jobs", Name: "worker"}

	testCases := []struct {
		name             string
		services         []servicedomain.Info
		seed             []domain.Embedding
		expected         []servicedomain.Info
		expectedReused   int
		expectedRemoved  string
		expectedStatus   string
		expectedIndexLen int
	}{
		{
			name: "one service", services: []servicedomain.Info{api, worker},
			seed: []domain.Embedding{
				validEmbedding(api, "model", []float64{1, 0}, updatedAt),
				validEmbedding(db, "model", []float64{0.5, 0.5}, updatedAt),
				validEmbedding(worker, "model", []float64{0, 1}, updatedAt),
			},
			expected: []servicedomain.Info{api, worker}, expectedReused: 1,
			expectedRemoved: "app\x00db", expectedStatus: "success", expectedIndexLen: 2,
		},
		{
			name: "all services in target stack", services: []servicedomain.Info{worker},
			seed: []domain.Embedding{
				validEmbedding(api, "model", []float64{1, 0}, updatedAt),
				validEmbedding(worker, "model", []float64{0, 1}, updatedAt),
			},
			expected: []servicedomain.Info{worker}, expectedReused: 0,
			expectedRemoved: "app\x00api", expectedStatus: "success", expectedIndexLen: 1,
		},
		{
			name: "last service in catalog", services: nil,
			seed:     []domain.Embedding{validEmbedding(api, "model", []float64{1, 0}, updatedAt)},
			expected: nil, expectedReused: 0,
			expectedRemoved: "app\x00api", expectedStatus: "empty", expectedIndexLen: 0,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			repository := newMemoryEmbeddingRepository(t)
			require.NoError(t, repository.Replace(t.Context(), testCase.seed))
			ctrl := gomock.NewController(t)
			embedder := domain.NewMockEmbedder(ctrl)
			observer := NewMockObserver(ctrl)
			expectDocumentMetrics(observer, 0, testCase.expectedReused)
			observer.EXPECT().RecordIndexRebuild(
				testCase.expectedStatus,
				testCase.expectedIndexLen,
				gomock.Any(),
				gomock.Any(),
			)
			index := NewIndex()
			require.NoError(t, index.Replace([]servicedomain.Info{{Stack: "old", Name: "service"}}, [][]float64{{1, 0}}))
			subscriber := NewIndexSubscriber(
				serviceStore(t, testCase.services),
				embedder,
				"model",
				testEmbeddingEndpoint,
				index,
				repository,
				observer,
			)

			require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))
			actual := readEmbeddings(t, repository)
			assert.Len(t, actual, len(testCase.expected))
			for _, entry := range actual {
				assert.NotEqual(t, testCase.expectedRemoved, serviceKey(entry.Stack, entry.Service))
			}
			if testCase.expected == nil {
				assert.Empty(t, index.get().services)
			} else {
				assert.Equal(t, testCase.expected, index.get().services)
			}
		})
	}
}

func TestIndexSubscriberInvalidatesOnlyTargetStackEntries(t *testing.T) {
	serviceInfo := servicedomain.Info{Stack: "app", Name: "api", Image: "api:v1"}
	other := servicedomain.Info{Stack: "jobs", Name: "worker", Image: "worker:v1"}
	updatedAt := time.Date(2026, time.November, 29, 20, 0, 0, 0, time.UTC)

	testCases := []struct {
		name     string
		model    string
		endpoint string
		mutate   func(*domain.Embedding)
	}{
		{name: "embedding model", model: "new-model", endpoint: testEmbeddingEndpoint},
		{name: "endpoint hash", model: "model", endpoint: "https://other.example/v1"},
		{name: "document version", model: "model", endpoint: testEmbeddingEndpoint, mutate: func(entry *domain.Embedding) {
			entry.DocumentVersion++
		}},
		{name: "document hash", model: "model", endpoint: testEmbeddingEndpoint, mutate: func(entry *domain.Embedding) {
			entry.DocumentHash = "stale"
		}},
		{name: "empty vector", model: "model", endpoint: testEmbeddingEndpoint, mutate: func(entry *domain.Embedding) {
			entry.Vector = nil
		}},
		{name: "damaged dimensions", model: "model", endpoint: testEmbeddingEndpoint, mutate: func(entry *domain.Embedding) {
			entry.Dimensions++
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			target := validEmbedding(serviceInfo, "model", []float64{1, 0}, updatedAt)
			if testCase.mutate != nil {
				testCase.mutate(&target)
			}
			otherEntry := validEmbedding(other, "model", []float64{0, 1}, updatedAt)
			repository := newMemoryEmbeddingRepository(t)
			require.NoError(t, repository.Replace(t.Context(), []domain.Embedding{target, otherEntry}))

			ctrl := gomock.NewController(t)
			embedder := domain.NewMockEmbedder(ctrl)
			embedder.EXPECT().Embed(gomock.Any(), testCase.model, gomock.Len(1)).Return(
				[][]float64{{0.75, 0.25}}, domain.TokenUsage{}, nil,
			)
			observer := NewMockObserver(ctrl)
			expectDocumentMetrics(observer, 1, 0)
			observer.EXPECT().RecordIndexRebuild(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any())
			subscriber := NewIndexSubscriber(
				serviceStore(t, []servicedomain.Info{serviceInfo, other}),
				embedder,
				testCase.model,
				testCase.endpoint,
				NewIndex(),
				repository,
				observer,
			)

			require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))
			actual := readEmbeddings(t, repository)
			assert.Equal(t, otherEntry, embeddingFor(t, actual, "jobs", "worker"))
			updated := embeddingFor(t, actual, "app", "api")
			assert.Equal(t, testCase.model, updated.EmbeddingModel)
			assert.Equal(t, embeddingEndpointHash(testCase.endpoint), updated.EndpointHash)
			assert.Equal(t, domain.ServiceDocumentVersion, updated.DocumentVersion)
			assert.Equal(t, []float64{0.75, 0.25}, updated.Vector)
		})
	}
}

func TestIndexSubscriberFullCatalogRefreshReusesAndRemoves(t *testing.T) {
	ctrl := gomock.NewController(t)
	managed := servicedomain.Info{Stack: "app", Name: "api", DockerID: "managed", Managed: true}
	external := servicedomain.Info{Stack: "app", Name: "external", DockerID: "external"}
	standalone := servicedomain.Info{Name: "standalone", DockerID: "standalone", FullName: "standalone",
		Environment: map[string]string{"TOKEN": "private-value"}}
	stale := servicedomain.Info{Stack: "gone", Name: "stale"}
	updatedAt := time.Now().Add(-time.Hour).UTC()
	repository := newMemoryEmbeddingRepository(t)
	reused := validEmbedding(managed, "model", []float64{1, 0}, updatedAt)
	require.NoError(t, repository.Replace(t.Context(), []domain.Embedding{reused,
		validEmbedding(stale, "model", []float64{0, 1}, updatedAt)}))
	embedder := domain.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(2)).DoAndReturn(
		func(_ context.Context, _ string, inputs []string) ([][]float64, domain.TokenUsage, error) {
			assert.Contains(t, inputs[0], "service=external")
			assert.Contains(t, inputs[1], "docker_id=standalone")
			assert.Contains(t, inputs[1], "managed=false")
			for _, input := range inputs {
				assert.NotContains(t, input, "private-value")
				assert.NotContains(t, input, "TOKEN")
			}
			return [][]float64{{0, 1}, {0.5, 0.5}}, domain.TokenUsage{}, nil
		})
	observer := NewMockObserver(ctrl)
	expectDocumentMetrics(observer, 2, 1)
	observer.EXPECT().RecordIndexRebuild("success", 3, gomock.Any(), gomock.Any())
	expectDocumentMetrics(observer, 0, 3)
	observer.EXPECT().RecordIndexRebuild("success", 3, gomock.Any(), gomock.Any())
	index := NewIndex()
	subscriber := NewIndexSubscriber(serviceStore(t, []servicedomain.Info{managed, external, standalone}),
		embedder, "model", testEmbeddingEndpoint, index, repository, observer)
	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("")))
	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("")))
	entries := readEmbeddings(t, repository)
	require.Len(t, entries, 3)
	assert.Equal(t, reused, embeddingFor(t, entries, "app", "api"))
	assert.Len(t, index.get().services, 3)
	for _, entry := range entries {
		assert.NotEqual(t, "gone", entry.Stack)
	}
}

func TestIndexSubscriberProviderFailureKeepsCacheAndIndex(t *testing.T) {
	oldService := servicedomain.Info{Stack: "app", Name: "api", Image: "api:v1"}
	current := oldService
	current.Image = "api:v2"
	oldEntry := validEmbedding(oldService, "model", []float64{1, 0}, time.Now().Add(-time.Hour).UTC())
	repository := newMemoryEmbeddingRepository(t)
	require.NoError(t, repository.Replace(t.Context(), []domain.Embedding{oldEntry}))
	index := NewIndex()
	require.NoError(t, index.Replace([]servicedomain.Info{{Stack: "old", Name: "service"}}, [][]float64{{0, 1}}))
	oldSnapshot := index.get()

	ctrl := gomock.NewController(t)
	embedder := domain.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(1)).Return(
		nil, domain.TokenUsage{}, assert.AnError,
	)
	observer := NewMockObserver(ctrl)
	observer.EXPECT().RecordIndexRebuild("error", 0, gomock.Any(), time.Time{})
	subscriber := NewIndexSubscriber(
		serviceStore(t, []servicedomain.Info{current}),
		embedder,
		"model",
		testEmbeddingEndpoint,
		index,
		repository,
		observer,
	)

	err := subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app"))
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, []domain.Embedding{oldEntry}, readEmbeddings(t, repository))
	assert.Equal(t, oldSnapshot, index.get())
}

func TestIndexSubscriberPersistenceFailureKeepsIndex(t *testing.T) {
	serviceInfo := servicedomain.Info{Stack: "app", Name: "api"}
	oldServices := []servicedomain.Info{{Stack: "old", Name: "service"}}
	index := NewIndex()
	require.NoError(t, index.Replace(oldServices, [][]float64{{1, 0}}))

	ctrl := gomock.NewController(t)
	repository := domain.NewMockEmbeddingRepository(ctrl)
	repository.EXPECT().ReadMetadata(gomock.Any()).Return(domain.EmbeddingMetadata{}, nil).AnyTimes()
	repository.EXPECT().ReadAll(gomock.Any()).Return(nil, nil)
	repository.EXPECT().ReplaceStack(gomock.Any(), "app", gomock.Len(1), gomock.Any()).Return(assert.AnError)
	embedder := domain.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(1)).Return(
		[][]float64{{0, 1}}, domain.TokenUsage{}, nil,
	)
	observer := NewMockObserver(ctrl)
	expectDocumentMetrics(observer, 1, 0)
	observer.EXPECT().RecordIndexRebuild("error", 0, gomock.Any(), time.Time{})
	subscriber := NewIndexSubscriber(
		serviceStore(t, []servicedomain.Info{serviceInfo}),
		embedder,
		"model",
		testEmbeddingEndpoint,
		index,
		repository,
		observer,
	)

	err := subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app"))
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, oldServices, index.get().services)
}

func TestIndexSubscriberRetryAfterPersistedSnapshotDoesNotEmbedAgain(t *testing.T) {
	serviceInfo := servicedomain.Info{Stack: "app", Name: "api", Image: "api:v1"}
	index := NewIndex()
	require.NoError(t, index.Replace([]servicedomain.Info{{Stack: "old", Name: "service"}}, [][]float64{{1, 0}}))

	ctrl := gomock.NewController(t)
	repository := domain.NewMockEmbeddingRepository(ctrl)
	var persisted []domain.Embedding
	var persistedMetadata domain.EmbeddingMetadata
	gomock.InOrder(
		repository.EXPECT().ReadAll(gomock.Any()).Return(nil, nil),
		repository.EXPECT().ReadMetadata(gomock.Any()).Return(domain.EmbeddingMetadata{}, nil),
		repository.EXPECT().ReplaceStack(gomock.Any(), "app", gomock.Len(1), gomock.Any()).DoAndReturn(
			func(_ context.Context, _ string, entries []domain.Embedding, metadata domain.EmbeddingMetadata) error {
				persisted, persistedMetadata = entries, metadata
				return nil
			},
		),
		repository.EXPECT().ReadAll(gomock.Any()).Return(nil, assert.AnError),
		repository.EXPECT().ReadAll(gomock.Any()).DoAndReturn(
			func(context.Context) ([]domain.Embedding, error) { return persisted, nil },
		),
		repository.EXPECT().ReadMetadata(gomock.Any()).DoAndReturn(
			func(context.Context) (domain.EmbeddingMetadata, error) { return persistedMetadata, nil },
		),
	)

	embedder := domain.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(1)).Return(
		[][]float64{{0, 1}}, domain.TokenUsage{}, nil,
	).Times(1)
	observer := NewMockObserver(ctrl)
	expectDocumentMetrics(observer, 1, 0)
	observer.EXPECT().RecordIndexRebuild("error", 0, gomock.Any(), time.Time{})
	expectDocumentMetrics(observer, 0, 1)
	observer.EXPECT().RecordIndexRebuild("success", 1, gomock.Any(), gomock.Any())
	subscriber := NewIndexSubscriber(
		serviceStore(t, []servicedomain.Info{serviceInfo}),
		embedder,
		"model",
		testEmbeddingEndpoint,
		index,
		repository,
		observer,
	)

	err := subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app"))
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, "old", index.get().services[0].Stack, "failed global read must not replace the index")
	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))
	assert.Equal(t, []servicedomain.Info{serviceInfo}, index.get().services)
}

func TestIndexSubscriberIncompleteGlobalCacheFallsBackUntilMissingStackIsUpdated(t *testing.T) {
	app := servicedomain.Info{Stack: "app", Name: "api", Metadata: servicedomain.Metadata{Description: "public API"}}
	jobs := servicedomain.Info{Stack: "jobs", Name: "worker", Metadata: servicedomain.Metadata{Description: "background jobs"}}
	updatedAt := time.Now().Add(-time.Hour).UTC()
	repository := newMemoryEmbeddingRepository(t)
	require.NoError(t, repository.Replace(t.Context(), []domain.Embedding{
		validEmbedding(app, "model", []float64{1, 0}, updatedAt),
	}))
	index := NewIndex()
	require.NoError(t, index.Replace([]servicedomain.Info{{Stack: "old", Name: "service"}}, [][]float64{{1, 0}}))

	ctrl := gomock.NewController(t)
	embedder := domain.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(1)).DoAndReturn(
		func(_ context.Context, _ string, inputs []string) ([][]float64, domain.TokenUsage, error) {
			require.Contains(t, inputs[0], "service=worker")
			return [][]float64{{0, 1}}, domain.TokenUsage{}, nil
		})
	observer := NewMockObserver(ctrl)
	expectDocumentMetrics(observer, 0, 1)
	observer.EXPECT().RecordIndexRebuild("success", 0, gomock.Any(), time.Time{})
	expectDocumentMetrics(observer, 1, 0)
	observer.EXPECT().RecordIndexRebuild("success", 2, gomock.Any(), gomock.Any())
	subscriber := NewIndexSubscriber(
		serviceStore(t, []servicedomain.Info{app, jobs}),
		embedder,
		"model",
		testEmbeddingEndpoint,
		index,
		repository,
		observer,
	)

	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app")))
	assert.Empty(t, index.get().services, "partial semantic indexes must not be served")
	require.NoError(t, subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("jobs")))
	assert.Equal(t, []servicedomain.Info{app, jobs}, index.get().services)

	embedder.EXPECT().Embed(gomock.Any(), "model", []string{"jobs"}).Return(
		[][]float64{{0, 1}}, domain.TokenUsage{}, nil,
	)
	retriever := NewRetriever(serviceStore(t, []servicedomain.Info{app, jobs}), embedder, "model", index, observer)
	plan, _, err := retriever.Plan(t.Context(), "jobs")
	require.NoError(t, err)
	assert.Equal(t, RetrievalPlanBranchSemantic, plan.Branch())
}

func TestIndexSubscriberReturnsCacheDecodeErrors(t *testing.T) {
	serviceInfo := servicedomain.Info{Stack: "app", Name: "api"}
	ctrl := gomock.NewController(t)
	repository := domain.NewMockEmbeddingRepository(ctrl)
	repository.EXPECT().ReadAll(gomock.Any()).Return(nil, errors.New("decode RAG embedding: invalid JSON"))
	observer := NewMockObserver(ctrl)
	observer.EXPECT().RecordIndexRebuild("error", 0, gomock.Any(), time.Time{})
	subscriber := NewIndexSubscriber(
		serviceStore(t, []servicedomain.Info{serviceInfo}),
		domain.NewMockEmbedder(ctrl),
		"model",
		testEmbeddingEndpoint,
		NewIndex(),
		repository,
		observer,
	)

	err := subscriber.Handle(t.Context(), serviceCatalogUpdatedEnvelope("app"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "decode RAG embedding")
}

func expectDocumentMetrics(observer *MockObserver, generated int, reused int) {
	observer.EXPECT().RecordEmbeddingDocuments(embeddingDocumentActionGenerated, generated)
	observer.EXPECT().RecordEmbeddingDocuments(embeddingDocumentActionReused, reused)
}

func readEmbeddings(t *testing.T, repository domain.EmbeddingRepository) []domain.Embedding {
	t.Helper()
	entries, err := repository.ReadAll(t.Context())
	require.NoError(t, err)
	return entries
}

func embeddingFor(t *testing.T, entries []domain.Embedding, stack string, service string) domain.Embedding {
	t.Helper()
	for _, entry := range entries {
		if entry.Stack == stack && entry.Service == service {
			return entry
		}
	}
	require.FailNow(t, "embedding not found", "stack=%s service=%s", stack, service)
	return domain.Embedding{}
}

func serviceCatalogUpdatedEnvelope(stack string) events.Envelope {
	return events.Envelope{Event: &events.ServiceCatalogUpdated{StackName: stack}}
}
