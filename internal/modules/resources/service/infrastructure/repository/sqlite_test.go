package repository

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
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

	full := domain.Info{
		Metadata:    domain.Metadata{Description: "d", RepositoryURL: "https://x"},
		Name:        "web",
		Stack:       "app",
		Image:       "nginx:1",
		Environment: map[string]string{"A": "b"},
		Spec:        swarm.ServiceSpec{Image: "nginx:1", Mode: "replicated", Replicas: 2},
	}
	other := domain.Info{Name: "api", Stack: "app"}
	foreign := domain.Info{Name: "db", Stack: "zzz"}
	require.NoError(t, store.ReplaceStack(t.Context(), "zzz", []domain.Info{foreign}))
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{full, other}))

	all, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.Info{other, full, foreign}, all, "sorted by stack/name")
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
	assert.Equal(t, []domain.Info{foreign}, all)
}

func TestServiceStoreReplaceStackRollsBack(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	keep := domain.Info{Name: "web", Stack: "app", Image: "i"}
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{keep}))

	require.Error(t, store.ReplaceStack(t.Context(), "app", []domain.Info{{Name: "x"}, {Name: ""}}))
	require.Error(t, store.ReplaceStack(t.Context(), "app", []domain.Info{{Name: "x"}, {Name: "x"}}))
	all, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.Info{keep}, all)
}

func TestServiceStoreReplaceStackOnce(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{{Name: "old", Stack: "app"}}))

	accepted, err := store.ReplaceStackOnce(t.Context(), "deploy-success", "app", []domain.Info{{
		Name: "api", Stack: "app", Image: "api:1",
	}})
	require.NoError(t, err)
	assert.True(t, accepted)

	accepted, err = store.ReplaceStackOnce(t.Context(), "deploy-success", "app", []domain.Info{{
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
	keep := domain.Info{Name: "old", Stack: "app"}
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{keep}))

	accepted, err := store.ReplaceStackOnce(t.Context(), "deploy-success", "app", []domain.Info{{Name: ""}})
	require.Error(t, err)
	assert.False(t, accepted)
	all, readErr := store.ReadAll(t.Context())
	require.NoError(t, readErr)
	assert.Equal(t, []domain.Info{keep}, all)

	accepted, err = store.ReplaceStackOnce(t.Context(), "deploy-success", "app", []domain.Info{{
		Name: "api", Stack: "app",
	}})
	require.NoError(t, err)
	assert.True(t, accepted, "failed replacement must not retain its receipt")
}

func TestServiceStoreExactStackReads(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	for _, stack := range []string{"app", "app-extra", "", "app' OR 1=1 --"} {
		require.NoError(t, store.ReplaceStack(t.Context(), stack, []domain.Info{{Name: "z", Stack: stack}, {Name: "a", Stack: stack}}))
	}
	for _, stack := range []string{"app", "app-extra", "app' OR 1=1 --", "missing", "ap", "APP"} {
		t.Run(stack, func(t *testing.T) {
			items, err := store.ReadByStack(t.Context(), stack)
			require.NoError(t, err)
			exists, err := store.StackExists(t.Context(), stack)
			require.NoError(t, err)
			if stack == "missing" || stack == "ap" || stack == "APP" {
				assert.Equal(t, []domain.Info{}, items)
				assert.False(t, exists)
			} else {
				assert.Equal(t, []domain.Info{{Name: "a", Stack: stack}, {Name: "z", Stack: stack}}, items)
				assert.True(t, exists)
			}
		})
	}
	exists, err := store.StackExists(t.Context(), "")
	require.NoError(t, err)
	assert.False(t, exists)
	// Existence must not decode payloads, even for a damaged catalog row.
	_, err = db.Exec(t.Context(), `UPDATE services SET payload = '"invalid"' WHERE stack = 'app'`)
	require.NoError(t, err)
	exists, err = store.StackExists(t.Context(), "app")
	require.NoError(t, err)
	assert.True(t, exists)
	_, err = store.ReadByStack(t.Context(), "app")
	require.Error(t, err)
}

func TestServiceStoreStackReadErrors(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	store := NewSQLStore(db)
	require.NoError(t, db.Close())
	_, err = store.ReadByStack(t.Context(), "app")
	require.Error(t, err)
	exists, err := store.StackExists(t.Context(), "app")
	require.Error(t, err)
	assert.False(t, exists)
}
