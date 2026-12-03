package assistant

import (
	"testing"

	"github.com/stretchr/testify/require"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/rag"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func newRAGRepository(t *testing.T) rag.EmbeddingRepository {
	t.Helper()
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return assistantrepository.NewEmbeddingRepository(db)
}
