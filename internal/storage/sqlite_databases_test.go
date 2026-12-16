package storage

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestOpenSQLiteDatabasesSharesCanonicalPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "swarm-deploy.sqlite")
	alias := filepath.Join(dir, "assistant.sqlite")
	require.NoError(t, os.Symlink(path, alias))

	databases, err := OpenSQLiteDatabases(t.Context(), dir, "", alias, true)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, databases.Close()) })

	assert.Same(t, databases.Default, databases.Assistant)
	assertSQLiteTableExists(t, databases.Default, "goose_db_version")
	assertSQLiteTableExists(t, databases.Default, assistantMigrationVersionTable)
}

func TestOpenSQLiteDatabasesSkipsDisabledAssistant(t *testing.T) {
	// A directory cannot be opened as an SQLite file.
	databases, err := OpenSQLiteDatabases(t.Context(), t.TempDir(), "", t.TempDir(), false)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, databases.Close()) })

	assertSQLiteTableExists(t, databases.Default, "outbox_events")
	assertSQLiteTableDoesNotExist(t, databases.Default, assistantMigrationVersionTable)
}

func TestOpenSQLiteDatabasesUsesIndependentFiles(t *testing.T) {
	dir := t.TempDir()
	primaryPath := filepath.Join(dir, "primary.sqlite")
	databases, err := OpenSQLiteDatabases(
		t.Context(), dir, primaryPath, filepath.Join(dir, "assistant.sqlite"), true,
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, databases.Close()) })

	assert.NotSame(t, databases.Default, databases.Assistant)
	assert.FileExists(t, primaryPath)
	assert.NoFileExists(t, filepath.Join(dir, "swarm-deploy.sqlite"))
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
	dir := t.TempDir()
	legacy, err := OpenSQLite(t.Context(), dir)
	require.NoError(t, err)
	_, err = legacy.Exec(t.Context(),
		"INSERT INTO assistant_chats (id, title, created_at, updated_at) VALUES (?, ?, ?, ?)",
		"existing-chat", "Existing chat", 1, 1,
	)
	require.NoError(t, err)
	require.NoError(t, legacy.Close())

	databases, err := OpenSQLiteDatabases(t.Context(), dir, "", "", true)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, databases.Close()) })

	var title string
	require.NoError(t, databases.Assistant.Get(t.Context(), &title, "SELECT title FROM assistant_chats WHERE id = ?", "existing-chat"))
	assert.Equal(t, "Existing chat", title)
	var applied int
	require.NoError(t, databases.Assistant.Get(
		t.Context(), &applied,
		"SELECT COUNT(*) FROM assistant_goose_db_version WHERE version_id = 1 AND is_applied = TRUE",
	))
	assert.Equal(t, 1, applied)
}

func TestAssistantMigrationsRejectUntrackedDatabase(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "assistant.sqlite")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.ExecContext(t.Context(), "CREATE TABLE assistant_chats (id TEXT PRIMARY KEY)")
	require.NoError(t, err)

	_, err = OpenSQLiteDatabases(t.Context(), dir, "", path, true)
	require.ErrorContains(t, err, "existing SQLite database has no assistant migration history")

	var count int
	err = db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM sqlite_schema WHERE name = ?", assistantMigrationVersionTable).Scan(&count)
	require.NoError(t, err)
	assert.Zero(t, count)
}

func TestAssistantDatabaseReopensWithAnAddedColumn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "assistant.sqlite")
	databases, err := OpenSQLiteDatabases(t.Context(), dir, "", path, true)
	require.NoError(t, err)
	_, err = databases.Assistant.Exec(t.Context(), "ALTER TABLE assistant_chats ADD COLUMN storage_test_added_column INTEGER")
	require.NoError(t, err)
	require.NoError(t, databases.Close())

	reopened, err := OpenSQLiteDatabases(t.Context(), dir, "", path, true)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Close()) })

	var count int
	require.NoError(t, reopened.Assistant.Get(
		t.Context(), &count, "SELECT COUNT(*) FROM pragma_table_info('assistant_chats') WHERE name = 'storage_test_added_column'",
	))
	assert.Equal(t, 1, count)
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
