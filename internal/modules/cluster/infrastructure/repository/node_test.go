package repository

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func TestNodeStorePhysicalContentAndRoundTrip(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewNodeRepository(db)

	empty, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Empty(t, empty)

	full := domain.Node{
		ID: "n2", Hostname: "alpha", Status: "ready", Availability: "active",
		ManagerStatus: domain.ManagerStatusWorker, EngineVersion: "28", Addr: "10.0.0.2",
		PlatformOS: "linux", PlatformArchitecture: "aarch64",
		CPUNano: 4, MemoryBytes: 8, Labels: map[string]string{"zone": "a"},
	}
	sparse := domain.Node{ID: `n"1`, Hostname: `beta"worker`}
	require.NoError(t, store.ReplaceSnapshot(t.Context(), []domain.Node{sparse, full}))
	observed, found, err := store.ReadByID(t.Context(), full.ID)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, full, observed)
	_, found, err = store.ReadByID(t.Context(), "missing")
	require.NoError(t, err)
	assert.False(t, found)

	nodes, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.Node{full, sparse}, nodes, "sorted by hostname")
	lookup, err := store.Lookup(t.Context())
	require.NoError(t, err)
	assert.Equal(t, full, lookup["n2"])

	var row struct {
		ID          string `db:"id"`
		Hostname    string `db:"hostname"`
		HasID       int    `db:"has_id"`
		HasHostname int    `db:"has_hostname"`
	}
	require.NoError(t, db.Get(t.Context(), &row, `SELECT id,hostname,
		json_type(payload,'$.id') IS NOT NULL AS has_id,
		json_type(payload,'$.hostname') IS NOT NULL AS has_hostname
		FROM nodes WHERE id='n2'`))
	assert.Equal(t, "n2", row.ID)
	assert.Equal(t, "alpha", row.Hostname)
	assert.Zero(t, row.HasID)
	assert.Zero(t, row.HasHostname)

	var payload string
	require.NoError(t, db.Get(t.Context(), &payload, "SELECT payload FROM nodes WHERE id='n2'"))
	assert.JSONEq(t, `{"status":"ready","availability":"active","manager_status":"worker","engine_version":"28",
		"platform_os":"linux","platform_architecture":"aarch64",
		"addr":"10.0.0.2","cpu_nano":4,"memory_bytes":8,"labels":{"zone":"a"}}`, payload)

	var identities int
	require.NoError(t, db.Get(t.Context(), &identities, "SELECT count(*) FROM node_identities"))
	assert.Equal(t, 2, identities)

	require.NoError(t, store.ReplaceSnapshot(t.Context(), nil))
	nodes, err = store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Empty(t, nodes)
	require.NoError(t, db.Get(t.Context(), &identities, "SELECT count(*) FROM node_identities"))
	assert.Equal(t, 2, identities, "identities survive snapshot replacement")
}

func TestNodeStoreReplaceRollsBackOnDuplicate(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewNodeRepository(db)
	require.NoError(t, store.ReplaceSnapshot(t.Context(), []domain.Node{{ID: "keep", Hostname: "h"}}))

	require.Error(t, store.ReplaceSnapshot(t.Context(), []domain.Node{{ID: "d", Hostname: "x"}, {ID: "d", Hostname: "y"}}))
	nodes, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.Node{{ID: "keep", Hostname: "h"}}, nodes)
}

// Read pre-existing rows rather than generating them with the new repository.
func TestNodeStoreReadsExistingRowsAndIdentities(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	const legacyPayload = `{"status":"down","availability":"drain","manager_status":"unreachable","engine_version":"28",
		"addr":"10.0.0.3","cpu_nano":8000000000,"memory_bytes":34359738368,"labels":{"zone":"east"}}`
	const sparsePayload = `{"status":"","availability":"","manager_status":"","engine_version":"","addr":"",
		"cpu_nano":0,"memory_bytes":0,"labels":null}`
	for _, row := range []struct{ id, hostname, payload string }{
		{"legacy", "manager", legacyPayload},
		{"sparse", "worker", sparsePayload},
		{"null", "zero", "null"},
	} {
		_, err = db.Exec(t.Context(), "INSERT INTO nodes (id, hostname, payload) VALUES (?, ?, ?)",
			row.id, row.hostname, row.payload)
		require.NoError(t, err)
		_, err = db.Exec(t.Context(), "INSERT INTO node_identities (id) VALUES (?)", row.id)
		require.NoError(t, err)
	}

	store := NewNodeRepository(db)
	want := []domain.Node{
		{
			ID: "legacy", Hostname: "manager", Status: "down", Availability: "drain",
			ManagerStatus: domain.ManagerStatusUnreachable, EngineVersion: "28", Addr: "10.0.0.3",
			CPUNano: 8_000_000_000, MemoryBytes: 34_359_738_368, Labels: map[string]string{"zone": "east"},
		},
		{ID: "sparse", Hostname: "worker"},
		{ID: "null", Hostname: "zero"},
	}
	nodes, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, want, nodes)
	for _, node := range want {
		observed, found, readErr := store.ReadByID(t.Context(), node.ID)
		require.NoError(t, readErr)
		assert.True(t, found)
		assert.Equal(t, node, observed)
	}

	// Replacing the snapshot must not forget legacy identities.
	require.NoError(t, store.ReplaceSnapshot(t.Context(), nil))
	store = NewNodeRepository(db)
	fresh, err := store.ObserveIdentity(t.Context(), "legacy")
	require.NoError(t, err)
	assert.False(t, fresh)
	fresh, err = store.ObserveIdentity(t.Context(), "new")
	require.NoError(t, err)
	assert.True(t, fresh)
	fresh, err = store.ObserveIdentity(t.Context(), "new")
	require.NoError(t, err)
	assert.False(t, fresh)
}
