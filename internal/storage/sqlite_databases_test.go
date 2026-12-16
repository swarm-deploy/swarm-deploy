package storage

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/migrations/sqlite"
	"go.uber.org/mock/gomock"
	_ "modernc.org/sqlite"
)

func TestOpenSQLiteDatabasesSharesCanonicalPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "database.sqlite")
	databases, err := OpenSQLiteDatabases(t.Context(), path, filepath.Join(dir, "nested", "..", "database.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, databases.Close()) })

	assert.Same(t, databases.Default, databases.Assistant)
	defaultDB, ok := databases.Default.(*SQLXDatabase)
	require.True(t, ok)
	assistantDB, ok := databases.Assistant.(*SQLXDatabase)
	require.True(t, ok)
	assert.Same(t, defaultDB.writer, assistantDB.writer)
	assertSQLiteTableExists(t, databases.Default, "goose_db_version")
	assertSQLiteTableExists(t, databases.Default, assistantMigrationVersionTable)
}

func TestOpenSQLiteDatabasesUsesIndependentFiles(t *testing.T) {
	dir := t.TempDir()
	databases, err := OpenSQLiteDatabases(
		t.Context(), filepath.Join(dir, "default.sqlite"), filepath.Join(dir, "assistant.sqlite"),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, databases.Close()) })

	assert.NotSame(t, databases.Default, databases.Assistant)
	assertSQLiteTableExists(t, databases.Default, "outbox_events")
	assertSQLiteTableExists(t, databases.Default, "assistant_chats")
	assertSQLiteTableDoesNotExist(t, databases.Assistant, "outbox_events")
	assertSQLiteTableExists(t, databases.Assistant, "assistant_chats")
	assertSQLiteTableExists(t, databases.Assistant, "assistant_turns")
	assertSQLiteTableExists(t, databases.Assistant, "assistant_rag_embeddings")
	assertSQLiteTableExists(t, databases.Assistant, "assistant_rag_metadata")
	assertSQLiteTableExists(t, databases.Assistant, assistantMigrationVersionTable)
}

func TestAssistantMigrationsAdoptCommonMigrationSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "existing.sqlite")
	legacy, err := openSQLiteFile(t.Context(), path, sqlitemigrations.Files, "")
	require.NoError(t, err)
	require.NoError(t, legacy.Close())

	databases, err := OpenSQLiteDatabases(t.Context(), path, path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, databases.Close()) })

	assertSQLiteTableExists(t, databases.Default, assistantMigrationVersionTable)
	var version int
	require.NoError(t, databases.Default.Get(
		t.Context(), &version,
		"SELECT MAX(version_id) FROM assistant_goose_db_version WHERE is_applied = TRUE",
	))
	assert.Equal(t, 1, version)
}

func TestAssistantMigrationsRejectIncompatibleExistingSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "assistant.sqlite")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE assistant_chats (
        id TEXT NOT NULL PRIMARY KEY,
        title TEXT NOT NULL,
        created_at TIMESTAMP NOT NULL,
        updated_at TIMESTAMP NOT NULL,
        input_tokens INTEGER,
        output_tokens INTEGER,
        total_tokens INTEGER,
        created_by TEXT,
        unread BOOLEAN NOT NULL DEFAULT FALSE,
        primary_artifact TEXT,
        read_only BOOLEAN NOT NULL DEFAULT FALSE,
        incident_investigation BOOLEAN NOT NULL DEFAULT FALSE
    )`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	_, err = OpenSQLiteDatabases(t.Context(), filepath.Join(t.TempDir(), "default.sqlite"), path)
	require.ErrorContains(t, err, "validate assistant database")
	require.ErrorContains(t, err, "assistant_chats is missing expected constraint")
}

func TestSQLiteDatabasesClosesUniqueConnectionsOnce(t *testing.T) {
	tests := []struct {
		name   string
		shared bool
	}{
		{name: "shared", shared: true},
		{name: "split"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defaultDB := NewMockDatabase(ctrl)
			defaultDB.EXPECT().Close().Return(nil).Times(1)
			assistantDB := Database(defaultDB)
			if !testCase.shared {
				assistant := NewMockDatabase(ctrl)
				assistant.EXPECT().Close().Return(nil).Times(1)
				assistantDB = assistant
			}
			databases := newSQLiteDatabases(defaultDB, assistantDB)
			require.NoError(t, databases.Close())
			require.NoError(t, databases.Close())
		})
	}
}

func assertSQLiteTableExists(t *testing.T, db Database, table string) {
	t.Helper()
	var count int
	require.NoError(t, db.Get(
		t.Context(), &count, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table,
	))
	assert.Equal(t, 1, count, table)
}

func assertSQLiteTableDoesNotExist(t *testing.T, db Database, table string) {
	t.Helper()
	var count int
	require.NoError(t, db.Get(
		t.Context(), &count, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table,
	))
	assert.Zero(t, count, table)
}
