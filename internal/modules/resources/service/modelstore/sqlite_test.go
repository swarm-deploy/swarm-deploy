package modelstore

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/enrichment/metadata"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

func TestServiceStorePhysicalContentAndRoundTrip(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)

	empty, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Empty(t, empty)
	_, found, err := store.Find(t.Context(), "s", "missing")
	require.NoError(t, err)
	assert.False(t, found)

	full := model.Info{
		Metadata:    metadata.Metadata{Description: "d", RepositoryURL: "https://x"},
		Name:        "web",
		Stack:       "app",
		Image:       "nginx:1",
		Environment: map[string]string{"A": "b"},
		Spec:        swarm.ServiceSpec{Image: "nginx:1", Mode: "replicated", Replicas: 2},
	}
	other := model.Info{Name: "api", Stack: "app"}
	foreign := model.Info{Name: "db", Stack: "zzz"}
	require.NoError(t, store.ReplaceStack(t.Context(), "zzz", []model.Info{foreign}))
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []model.Info{full, other}))

	all, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []model.Info{other, full, foreign}, all, "sorted by stack/name")
	got, found, err := store.Find(t.Context(), "app", "web")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, full, got)

	var row struct {
		Stack    string `db:"stack"`
		Name     string `db:"name"`
		HasStack int    `db:"has_stack"`
		HasName  int    `db:"has_name"`
	}
	require.NoError(t, db.Get(t.Context(), &row, `SELECT stack,name,
		json_type(payload,'$.stack') IS NOT NULL AS has_stack,
		json_type(payload,'$.name') IS NOT NULL AS has_name
		FROM services WHERE stack='app' AND name='web'`))
	assert.Equal(t, "app", row.Stack)
	assert.Equal(t, "web", row.Name)
	assert.Zero(t, row.HasStack)
	assert.Zero(t, row.HasName)

	// replacing one stack leaves others intact and empty replacement removes the stack.
	require.NoError(t, store.ReplaceStack(t.Context(), "app", nil))
	all, err = store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []model.Info{foreign}, all)
}

func TestServiceStoreReplaceStackRollsBack(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	keep := model.Info{Name: "web", Stack: "app", Image: "i"}
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []model.Info{keep}))

	require.Error(t, store.ReplaceStack(t.Context(), "app", []model.Info{{Name: "x"}, {Name: ""}}))
	require.Error(t, store.ReplaceStack(t.Context(), "app", []model.Info{{Name: "x"}, {Name: "x"}}))
	all, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []model.Info{keep}, all)
}

func TestServiceStoreReplaceStackOnce(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []model.Info{{Name: "old", Stack: "app"}}))

	accepted, err := store.ReplaceStackOnce(t.Context(), "deploy-success", "app", []model.Info{{
		Name: "api", Stack: "app", Image: "api:1",
	}})
	require.NoError(t, err)
	assert.True(t, accepted)

	accepted, err = store.ReplaceStackOnce(t.Context(), "deploy-success", "app", []model.Info{{
		Name: "api", Stack: "app", Image: "api:2",
	}})
	require.NoError(t, err)
	assert.False(t, accepted)
	stored, found, err := store.Find(t.Context(), "app", "api")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "api:1", stored.Image)
}

func TestServiceStoreReplaceStackOnceRollsBackReceiptAndCatalog(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	keep := model.Info{Name: "old", Stack: "app"}
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []model.Info{keep}))

	accepted, err := store.ReplaceStackOnce(t.Context(), "deploy-success", "app", []model.Info{{Name: ""}})
	require.Error(t, err)
	assert.False(t, accepted)
	all, readErr := store.ReadAll(t.Context())
	require.NoError(t, readErr)
	assert.Equal(t, []model.Info{keep}, all)

	accepted, err = store.ReplaceStackOnce(t.Context(), "deploy-success", "app", []model.Info{{
		Name: "api", Stack: "app",
	}})
	require.NoError(t, err)
	assert.True(t, accepted, "failed replacement must not retain its receipt")
}

func TestReplaceUnmanagedSnapshotIsAtomicAndOrderIndependent(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	old := []model.Info{{Stack: "old", Name: "stale"}}
	_, err = store.ReplaceUnmanagedSnapshot(t.Context(), old)
	require.NoError(t, err)
	for _, invalid := range [][]model.Info{
		{{Stack: "app", Name: "api"}, {Name: ""}},
		{{Stack: "app", Name: "api"}, {Stack: "app", Name: "api"}},
	} {
		changed, replaceErr := store.ReplaceUnmanagedSnapshot(t.Context(), invalid)
		require.Error(t, replaceErr)
		assert.False(t, changed)
		all, readErr := store.ReadAll(t.Context())
		require.NoError(t, readErr)
		assert.Equal(t, old, all)
	}
	next := []model.Info{{Stack: "app", Name: "api", DockerID: "1", FullName: "app_api", Managed: true},
		{Name: "standalone", DockerID: "2", FullName: "standalone"}}
	changed, err := store.ReplaceUnmanagedSnapshot(t.Context(), next)
	require.NoError(t, err)
	assert.True(t, changed)
	next[0], next[1] = next[1], next[0]
	changed, err = store.ReplaceUnmanagedSnapshot(t.Context(), next)
	require.NoError(t, err)
	assert.False(t, changed)
	all, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, next, all)
	changed, err = store.ReplaceUnmanagedSnapshot(t.Context(), nil)
	require.NoError(t, err)
	assert.True(t, changed)
	changed, err = store.ReplaceUnmanagedSnapshot(t.Context(), []model.Info{})
	require.NoError(t, err)
	assert.False(t, changed)
}

func TestServiceStoreDecodesLegacyPayload(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec(t.Context(), `INSERT INTO services (stack,name,payload) VALUES ('app','api','{"image":"nginx:1"}')`)
	require.NoError(t, err)
	info, found, err := NewSQLStore(db).Find(t.Context(), "app", "api")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "nginx:1", info.Image)
	assert.Empty(t, info.DockerID)
	assert.False(t, info.Managed)
}

func TestCatalogWritesRespectOwnership(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	managed := model.Info{Stack: "app", Name: "managed", Image: "gitops:1"}
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []model.Info{managed}))
	external := model.Info{Stack: "app", Name: "external", Image: "external:1", Managed: true}
	gone := model.Info{Stack: "app", Name: "gone"}
	changed, err := store.ReplaceUnmanagedSnapshot(t.Context(), []model.Info{external, gone})
	require.NoError(t, err)
	assert.True(t, changed)
	external.Image = "external:2"
	// Even a conflicting observation with a Docker managed label cannot replace a GitOps row.
	conflict := managed
	conflict.Image, conflict.Managed = "stale:1", true
	added := model.Info{Name: "standalone", DockerID: "docker-id", FullName: "standalone"}
	changed, err = store.ReplaceUnmanagedSnapshot(t.Context(), []model.Info{conflict, external, added})
	require.NoError(t, err)
	assert.True(t, changed)
	all, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []model.Info{added, external, managed}, all)
	var owner string
	require.NoError(t, db.Get(t.Context(), &owner, "SELECT managed_by FROM services WHERE name='managed'"))
	assert.Equal(t, "gitops", owner)
	var externalCount int
	require.NoError(t, db.Get(t.Context(), &externalCount, "SELECT count(*) FROM services WHERE managed_by IS NULL"))
	assert.Equal(t, 2, externalCount, "Docker managed labels do not determine catalog ownership")

	// Deployment adopts one external row, removes stale managed rows and leaves its external neighbor.
	deployment := external
	deployment.Image = "gitops:2"
	changed, err = store.ReplaceStackOnce(t.Context(), "deployment", "app", []model.Info{deployment})
	require.NoError(t, err)
	assert.True(t, changed)
	require.NoError(t, db.Get(t.Context(), &owner, "SELECT managed_by FROM services WHERE name='external'"))
	assert.Equal(t, "gitops", owner)
	changed, err = store.ReplaceUnmanagedSnapshot(t.Context(), []model.Info{external, added})
	require.NoError(t, err)
	assert.False(t, changed, "bootstrap must skip the newly adopted row")
	all, err = store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []model.Info{added, deployment}, all)
}
