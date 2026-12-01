package rag

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func TestSQLRepositoryUsesAssistantDatabaseWhenSplit(t *testing.T) {
	dir := t.TempDir()
	databases, err := storage.OpenSQLiteDatabases(
		t.Context(), filepath.Join(dir, "default.sqlite"), filepath.Join(dir, "assistant.sqlite"),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, databases.Close()) })

	repository := NewSQLRepository(databases.Assistant)
	entry := Embedding{
		Stack: "app", Service: "api", EmbeddingModel: "model", EndpointHash: "endpoint",
		DocumentVersion: 1, DocumentHash: "hash", Dimensions: 2, Vector: []float64{1, 0},
		UpdatedAt: time.Now().UTC(),
	}
	require.NoError(t, repository.Replace(t.Context(), []Embedding{entry}))

	var defaultCount, assistantCount int
	require.NoError(t, databases.Default.Get(
		t.Context(), &defaultCount, "SELECT COUNT(*) FROM assistant_rag_embeddings",
	))
	require.NoError(t, databases.Assistant.Get(
		t.Context(), &assistantCount, "SELECT COUNT(*) FROM assistant_rag_embeddings",
	))
	assert.Zero(t, defaultCount)
	assert.Equal(t, 1, assistantCount)
}

func newSQLRepository(t *testing.T) (*SQLRepository, storage.Database) {
	t.Helper()
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return NewSQLRepository(db), db
}

func TestSQLRepositoryRoundTrip(t *testing.T) {
	repository, db := newSQLRepository(t)
	updatedAt := time.Date(2026, time.November, 30, 1, 2, 3, 456, time.UTC)
	entries := []Embedding{
		{
			Stack: "jobs", Service: "worker", EmbeddingModel: "text-embedding-3-small",
			EndpointHash:    embeddingEndpointHash(testEmbeddingEndpoint),
			DocumentVersion: 1, DocumentHash: "hash-worker", Dimensions: 3,
			Vector: []float64{0.1, -0.25, 0.75}, UpdatedAt: updatedAt,
		},
		{
			Stack: "app", Service: "api", EmbeddingModel: "text-embedding-3-small",
			EndpointHash:    embeddingEndpointHash(testEmbeddingEndpoint),
			DocumentVersion: 1, DocumentHash: "hash-api", Dimensions: 3,
			Vector: []float64{1, 0, 0.5}, UpdatedAt: updatedAt,
		},
	}

	require.NoError(t, repository.Replace(t.Context(), entries))
	actual, err := repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []Embedding{entries[1], entries[0]}, actual, "entries must be returned in stack/service order")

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

func TestSQLRepositoryReplaceIsCompleteAndTransactional(t *testing.T) {
	repository, _ := newSQLRepository(t)
	now := time.Now().UTC()
	old := Embedding{
		Stack: "old", Service: "api", EmbeddingModel: "model", DocumentVersion: 1,
		DocumentHash: "old", Dimensions: 1, Vector: []float64{1}, UpdatedAt: now,
	}
	require.NoError(t, repository.Replace(t.Context(), []Embedding{old}))

	replacement := Embedding{
		Stack: "new", Service: "worker", EmbeddingModel: "model", DocumentVersion: 1,
		DocumentHash: "new", Dimensions: 1, Vector: []float64{2}, UpdatedAt: now,
	}
	require.NoError(t, repository.Replace(t.Context(), []Embedding{replacement}))
	actual, err := repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []Embedding{replacement}, actual)

	duplicate := replacement
	duplicate.Vector = []float64{3}
	require.Error(t, repository.Replace(t.Context(), []Embedding{replacement, duplicate}))
	actual, err = repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []Embedding{replacement}, actual, "failed replacement must roll back the delete")

	require.NoError(t, repository.Replace(t.Context(), nil))
	actual, err = repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Empty(t, actual)
}

func TestSQLRepositoryReplaceStackIsScopedAndTransactional(t *testing.T) {
	repository, _ := newSQLRepository(t)
	now := time.Now().UTC()
	appAPI := Embedding{
		Stack: "app", Service: "api", EmbeddingModel: "model", EndpointHash: "endpoint",
		DocumentVersion: 1, DocumentHash: "api-v1", Dimensions: 1,
		Vector: []float64{1}, UpdatedAt: now,
	}
	appWorker := Embedding{
		Stack: "app", Service: "worker", EmbeddingModel: "model", EndpointHash: "endpoint",
		DocumentVersion: 1, DocumentHash: "worker-v1", Dimensions: 1,
		Vector: []float64{2}, UpdatedAt: now,
	}
	jobsWorker := Embedding{
		Stack: "jobs", Service: "worker", EmbeddingModel: "model", EndpointHash: "endpoint",
		DocumentVersion: 1, DocumentHash: "jobs-v1", Dimensions: 1,
		Vector: []float64{3}, UpdatedAt: now,
	}
	require.NoError(t, repository.Replace(t.Context(), []Embedding{appAPI, jobsWorker}))

	require.NoError(t, repository.ReplaceStack(t.Context(), "app", []Embedding{appWorker}, EmbeddingMetadata{}))
	actual, err := repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []Embedding{appWorker, jobsWorker}, actual, "other stacks must remain unchanged")

	require.NoError(t, repository.ReplaceStack(t.Context(), "app", nil, EmbeddingMetadata{}))
	actual, err = repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []Embedding{jobsWorker}, actual, "empty snapshot must clear only the target stack")

	require.NoError(t, repository.ReplaceStack(t.Context(), "app", []Embedding{appAPI}, EmbeddingMetadata{}))
	duplicate := appWorker
	require.Error(t, repository.ReplaceStack(t.Context(), "app", []Embedding{appWorker, duplicate}, EmbeddingMetadata{}))
	actual, err = repository.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(
		t,
		[]Embedding{appAPI, jobsWorker},
		actual,
		"failed replacement must roll back the target delete and inserts",
	)
}

func TestSQLRepositoryRejectsUndecodableStoredEmbedding(t *testing.T) {
	repository, db := newSQLRepository(t)
	_, err := db.Exec(t.Context(), `
		INSERT INTO assistant_rag_embeddings
		(stack,service,embedding_model,document_version,document_hash,dimensions,embedding,updated_at)
		VALUES (?,?,?,?,?,?,?,?)`,
		"app", "api", "model", 1, "hash", 1, `{"value":1}`, time.Now().UTC(),
	)
	require.NoError(t, err)

	_, err = repository.ReadAll(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "decode RAG embedding")
}

func TestSQLRepositoryMetadataCommitsWithStackSnapshot(t *testing.T) {
	repository, _ := newSQLRepository(t)
	absent, err := repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Zero(t, absent)
	old := Embedding{Stack: "app", Service: "api", EmbeddingModel: "model", EndpointHash: "endpoint",
		DocumentVersion: 1, DocumentHash: "api", Dimensions: 2, Vector: []float64{1, 0}, UpdatedAt: time.Now().UTC()}
	metadata := EmbeddingMetadata{EmbeddingModel: "model", EndpointHash: "endpoint", DocumentVersion: 1, Dimensions: 2}
	require.NoError(t, repository.ReplaceStack(t.Context(), "app", []Embedding{old}, metadata))
	replacement := old
	replacement.Dimensions = 3
	replacement.Vector = []float64{1, 0, 0}
	nextMetadata := metadata
	nextMetadata.Dimensions = 3
	// The metadata upsert precedes insertion; a duplicate must roll back both.
	require.Error(t, repository.ReplaceStack(t.Context(), "app", []Embedding{replacement, replacement}, nextMetadata))
	actual, err := repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Equal(t, metadata, actual)
	assert.Equal(t, []Embedding{old}, readEmbeddings(t, repository))
	require.NoError(t, repository.ReplaceStack(t.Context(), "app", []Embedding{replacement}, nextMetadata))
	actual, err = repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Equal(t, nextMetadata, actual)
	// Deleting a stack must not forget the dimension adopted by other stacks.
	require.NoError(t, repository.ReplaceStack(t.Context(), "app", nil, EmbeddingMetadata{}))
	actual, err = repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Equal(t, nextMetadata, actual)
	require.NoError(t, repository.Replace(t.Context(), nil))
	actual, err = repository.ReadMetadata(t.Context())
	require.NoError(t, err)
	assert.Zero(t, actual)
}
