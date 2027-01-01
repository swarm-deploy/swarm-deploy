package repository

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/rag"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"go.uber.org/mock/gomock"
)

func newEmbeddingRepository(t *testing.T) (*EmbeddingRepository, storage.Database) {
	t.Helper()
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return NewEmbeddingRepository(db), db
}

func TestEmbeddingRepositoryRoundTrip(t *testing.T) {
	repository, db := newEmbeddingRepository(t)
	updatedAt := time.Date(2026, time.November, 30, 1, 2, 3, 456, time.UTC)
	entries := []domain.Embedding{
		{
			Stack: "jobs", Service: "worker", EmbeddingModel: "text-embedding-3-small",
			EndpointHash:    "endpoint-hash",
			DocumentVersion: 1, DocumentHash: "hash-worker", Dimensions: 3,
			Vector: []float64{0.1, -0.25, 0.75}, UpdatedAt: updatedAt,
		},
		{
			Stack: "app", Service: "api", EmbeddingModel: "text-embedding-3-small",
			EndpointHash:    "endpoint-hash",
			DocumentVersion: 1, DocumentHash: "hash-api", Dimensions: 3,
			Vector: []float64{1, 0, 0.5}, UpdatedAt: updatedAt,
		},
	}

	require.NoError(t, repository.Replace(t.Context(), entries))
	actual, err := repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.Embedding{entries[1], entries[0]}, actual, "entries must be returned in stack/service order")

	var row struct {
		Embedding  string `db:"embedding"`
		Dimensions int    `db:"dimensions"`
	}
	require.NoError(t, db.Get(
		t.Context(), &row,
		"SELECT embedding, dimensions FROM assistant_rag_embeddings WHERE stack=? AND service=?",
		"app", "api",
	))
	assert.JSONEq(t, `[1,0,0.5]`, row.Embedding)
	assert.Equal(t, 3, row.Dimensions)
}

func TestEmbeddingRepositoryReplaceIsCompleteAndTransactional(t *testing.T) {
	repository, _ := newEmbeddingRepository(t)
	now := time.Now().UTC()
	old := domain.Embedding{
		Stack: "old", Service: "api", EmbeddingModel: "model", DocumentVersion: 1,
		DocumentHash: "old", Dimensions: 1, Vector: []float64{1}, UpdatedAt: now,
	}
	require.NoError(t, repository.Replace(t.Context(), []domain.Embedding{old}))

	replacement := domain.Embedding{
		Stack: "new", Service: "worker", EmbeddingModel: "model", DocumentVersion: 1,
		DocumentHash: "new", Dimensions: 1, Vector: []float64{2}, UpdatedAt: now,
	}
	require.NoError(t, repository.Replace(t.Context(), []domain.Embedding{replacement}))
	actual, err := repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.Embedding{replacement}, actual)

	duplicate := replacement
	duplicate.Vector = []float64{3}
	require.Error(t, repository.Replace(t.Context(), []domain.Embedding{replacement, duplicate}))
	actual, err = repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.Embedding{replacement}, actual, "failed replacement must roll back the delete")

	require.NoError(t, repository.Replace(t.Context(), nil))
	actual, err = repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Empty(t, actual)
}

func TestEmbeddingRepositoryReplaceStackIsScopedAndTransactional(t *testing.T) {
	repository, _ := newEmbeddingRepository(t)
	now := time.Now().UTC()
	appAPI := domain.Embedding{
		Stack: "app", Service: "api", EmbeddingModel: "model", EndpointHash: "endpoint",
		DocumentVersion: 1, DocumentHash: "api-v1", Dimensions: 1,
		Vector: []float64{1}, UpdatedAt: now,
	}
	appWorker := domain.Embedding{
		Stack: "app", Service: "worker", EmbeddingModel: "model", EndpointHash: "endpoint",
		DocumentVersion: 1, DocumentHash: "worker-v1", Dimensions: 1,
		Vector: []float64{2}, UpdatedAt: now,
	}
	jobsWorker := domain.Embedding{
		Stack: "jobs", Service: "worker", EmbeddingModel: "model", EndpointHash: "endpoint",
		DocumentVersion: 1, DocumentHash: "jobs-v1", Dimensions: 1,
		Vector: []float64{3}, UpdatedAt: now,
	}
	require.NoError(t, repository.Replace(t.Context(), []domain.Embedding{appAPI, jobsWorker}))

	require.NoError(t, repository.ReplaceStack(t.Context(), "app", []domain.Embedding{appWorker}, domain.EmbeddingMetadata{}))
	actual, err := repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.Embedding{appWorker, jobsWorker}, actual, "other stacks must remain unchanged")

	require.NoError(t, repository.ReplaceStack(t.Context(), "app", nil, domain.EmbeddingMetadata{}))
	actual, err = repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.Embedding{jobsWorker}, actual, "empty snapshot must clear only the target stack")

	require.NoError(t, repository.ReplaceStack(t.Context(), "app", []domain.Embedding{appAPI}, domain.EmbeddingMetadata{}))
	duplicate := appWorker
	require.Error(t, repository.ReplaceStack(t.Context(), "app", []domain.Embedding{appWorker, duplicate}, domain.EmbeddingMetadata{}))
	actual, err = repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(
		t,
		[]domain.Embedding{appAPI, jobsWorker},
		actual,
		"failed replacement must roll back the target delete and inserts",
	)
}

func TestEmbeddingRepositoryReplaceStackRejectsEntriesFromAnotherStack(t *testing.T) {
	repository, _ := newEmbeddingRepository(t)
	entry := domain.Embedding{
		Stack: "jobs", Service: "worker", EmbeddingModel: "model", EndpointHash: "endpoint",
		DocumentVersion: 1, DocumentHash: "worker", Dimensions: 1,
		Vector: []float64{1}, UpdatedAt: time.Now().UTC(),
	}

	err := repository.ReplaceStack(
		t.Context(), "app", []domain.Embedding{entry},
		domain.EmbeddingMetadata{EmbeddingModel: "model", EndpointHash: "endpoint", DocumentVersion: 1, Dimensions: 1},
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `entry belongs to stack "jobs"`)
	assert.Empty(t, readEmbeddings(t, repository))
	metadata, readErr := repository.ReadMetadata(t.Context())
	require.NoError(t, readErr)
	assert.Zero(t, metadata)
}

func TestEmbeddingRepositoryMarksUndecodableStoredEmbeddingInvalid(t *testing.T) {
	repository, db := newEmbeddingRepository(t)
	_, err := db.Exec(t.Context(), `
		INSERT INTO assistant_rag_embeddings
		(stack,service,embedding_model,document_version,document_hash,dimensions,embedding,updated_at)
		VALUES (?,?,?,?,?,?,?,?)`,
		"app", "api", "model", 1, "hash", 1, `{"value":1}`, time.Now().UTC(),
	)
	require.NoError(t, err)

	entries, err := repository.ReadAll(t.Context())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Empty(t, entries[0].Vector)
}

func TestEmbeddingRepositoryMetadataCommitsWithStackSnapshot(t *testing.T) {
	repository, _ := newEmbeddingRepository(t)
	absent, err := repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Zero(t, absent)
	old := domain.Embedding{Stack: "app", Service: "api", EmbeddingModel: "model", EndpointHash: "endpoint",
		DocumentVersion: 1, DocumentHash: "api", Dimensions: 2, Vector: []float64{1, 0}, UpdatedAt: time.Now().UTC()}
	metadata := domain.EmbeddingMetadata{EmbeddingModel: "model", EndpointHash: "endpoint", DocumentVersion: 1, Dimensions: 2}
	require.NoError(t, repository.ReplaceStack(t.Context(), "app", []domain.Embedding{old}, metadata))
	replacement := old
	replacement.Dimensions = 3
	replacement.Vector = []float64{1, 0, 0}
	nextMetadata := metadata
	nextMetadata.Dimensions = 3
	// The metadata upsert precedes insertion; a duplicate must roll back both.
	require.Error(t, repository.ReplaceStack(t.Context(), "app", []domain.Embedding{replacement, replacement}, nextMetadata))
	actual, err := repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Equal(t, metadata, actual)
	assert.Equal(t, []domain.Embedding{old}, readEmbeddings(t, repository))
	require.NoError(t, repository.ReplaceStack(t.Context(), "app", []domain.Embedding{replacement}, nextMetadata))
	actual, err = repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Equal(t, nextMetadata, actual)
	// Deleting a stack must not forget the dimension adopted by other stacks.
	require.NoError(t, repository.ReplaceStack(t.Context(), "app", nil, domain.EmbeddingMetadata{}))
	actual, err = repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Equal(t, nextMetadata, actual)
	require.NoError(t, repository.Replace(t.Context(), nil))
	actual, err = repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Zero(t, actual)
}

func TestEmbeddingRepositoryRestoresRAGIndexAfterDatabaseReopen(t *testing.T) {
	directory := t.TempDir()
	db, err := storage.OpenSQLite(t.Context(), directory)
	require.NoError(t, err)
	repository := NewEmbeddingRepository(db)
	services := []servicedomain.Info{{Stack: "app", Name: "api"}, {Stack: "app", Name: "worker"}}
	endpoint := "https://embedding.example/v1"
	digest := sha256.Sum256([]byte(endpoint))
	endpointHash := hex.EncodeToString(digest[:])
	updatedAt := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	builder := rag.NewServiceDocumentBuilder()
	embeddings := make([]domain.Embedding, 0, len(services))
	for index, service := range services {
		document := builder.Build(service)
		embeddings = append(embeddings, domain.Embedding{
			Stack: service.Stack, Service: service.Name, EmbeddingModel: "model", EndpointHash: endpointHash,
			DocumentVersion: domain.ServiceDocumentVersion, DocumentHash: builder.Hash(document), Dimensions: 2,
			Vector: []float64{float64(index), float64(1 - index)}, UpdatedAt: updatedAt,
		})
	}
	metadata := domain.EmbeddingMetadata{
		EmbeddingModel: "model", EndpointHash: endpointHash,
		DocumentVersion: domain.ServiceDocumentVersion, Dimensions: 2,
	}
	require.NoError(t, repository.ReplaceStack(t.Context(), "app", embeddings, metadata))
	require.NoError(t, db.Close())

	reopenedDB, err := storage.OpenSQLite(t.Context(), directory)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopenedDB.Close()) })
	reopened := NewEmbeddingRepository(reopenedDB)
	ctrl := gomock.NewController(t)
	serviceStore := rag.NewMockServiceStore(ctrl)
	serviceStore.EXPECT().List(gomock.Any(), servicedomain.ListFilter{}).Return(services, nil).AnyTimes()
	observer := rag.NewMockObserver(ctrl)
	observer.EXPECT().RecordIndexRestore("success", len(services), gomock.Any(), updatedAt)
	index := rag.NewIndex()
	require.NoError(t, rag.NewIndexRestorer(
		serviceStore, reopened, "model", endpoint, index, observer,
	).Restore(t.Context()))

	embedder := domain.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", []string{"worker"}).
		Return([][]float64{{1, 0}}, domain.TokenUsage{}, nil)
	plan, _, err := rag.NewRetriever(serviceStore, embedder, "model", index, metrics.NopAssistant{}).
		Plan(t.Context(), "worker")
	require.NoError(t, err)
	assert.Equal(t, rag.RetrievalPlanBranchSemantic, plan.Branch())
}

func readEmbeddings(t *testing.T, repository *EmbeddingRepository) []domain.Embedding {
	t.Helper()
	entries, err := repository.ReadAll(t.Context())
	require.NoError(t, err)
	return entries
}

func TestEmbeddingRepositoryFullSnapshotAndMetadataAreAtomic(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repository := NewEmbeddingRepository(db)
	metadata := domain.EmbeddingMetadata{EmbeddingModel: "model", EndpointHash: "endpoint", DocumentVersion: 2, Dimensions: 2}
	old := []domain.Embedding{{Stack: "old", Service: "old", Vector: []float64{1, 0}, Dimensions: 2}}
	require.NoError(t, repository.ReplaceSnapshot(t.Context(), old, metadata))
	invalid := []domain.Embedding{{Service: "duplicate", Vector: []float64{1, 0}}, {Service: "duplicate", Vector: []float64{0, 1}}}
	require.Error(t, repository.ReplaceSnapshot(t.Context(), invalid, domain.EmbeddingMetadata{Dimensions: 3}))
	entries, err := repository.ReadAll(t.Context())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "old", entries[0].Service)
	actualMetadata, err := repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Equal(t, metadata, actualMetadata)
	next := []domain.Embedding{{Service: "standalone", Vector: []float64{0, 1}, Dimensions: 2}}
	require.NoError(t, repository.ReplaceSnapshot(t.Context(), next, metadata))
	entries, err = repository.ReadAll(t.Context())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Empty(t, entries[0].Stack)
	assert.Equal(t, "standalone", entries[0].Service)
}
