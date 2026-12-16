package network

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func newNetworkStore(t *testing.T) (*SQLStore, storage.Database) {
	t.Helper()
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return NewSQLStore(db), db
}

func TestSQLStoreRoundTripSortingFilteringAndFind(t *testing.T) {
	store, db := newNetworkStore(t)
	createdAt := time.Date(2026, 12, 3, 10, 11, 12, 13, time.UTC)
	full := Info{
		ID: "id-b", Name: "backend", Stack: "app", Scope: "swarm", Driver: "overlay", CreatedAt: createdAt,
		Internal: true, Attachable: true, Ingress: true, Managed: true, EnableIPv4: true, EnableIPv6: true,
		ConfigOnly: true, ConfigFrom: "config", IPAMDriver: "default",
		Labels: map[string]string{"owner": "platform"}, Options: map[string]string{"encrypted": ""},
		IPAM: []IPAMConfig{{
			Subnet: "10.0.0.0/24", Gateway: "10.0.0.1", IPRange: "10.0.0.0/25",
			AuxAddresses: map[string]string{"router": "10.0.0.2"},
		}},
		Services: []ServiceEndpoint{{Name: "app_api", VIP: "10.0.0.10"}},
		Peers:    []Peer{{Name: "node-a", IP: "192.0.2.1"}},
	}
	sameName := Info{ID: "id-a", Name: "beta", Stack: "infra", Scope: "swarm", Driver: "overlay"}
	first := Info{ID: "id-z", Name: "alpha", Scope: "swarm", Driver: "overlay"}
	collision := Info{ID: "alpha", Name: "zeta", Scope: "swarm", Driver: "overlay"}
	require.NoError(t, store.ReplaceSnapshot(t.Context(), []Info{full, sameName, first, collision}))

	all, err := store.ReadAll(t.Context(), Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Info{first, full, sameName, collision}, all, "sorted by name then id")

	filtered, err := store.ReadAll(t.Context(), Filter{Stacks: []string{"app"}})
	require.NoError(t, err)
	assert.Equal(t, []Info{full}, filtered)
	filtered, err = store.ReadAll(t.Context(), Filter{Stacks: []string{"infra", "app"}})
	require.NoError(t, err)
	assert.Equal(t, []Info{full, sameName}, filtered, "stack filters use OR")

	byID, err := store.Find(t.Context(), "id-b")
	require.NoError(t, err)
	assert.Equal(t, full, byID)
	byName, err := store.Find(t.Context(), "backend")
	require.NoError(t, err)
	assert.Equal(t, full, byName)
	byID, err = store.Find(t.Context(), "alpha")
	require.NoError(t, err)
	assert.Equal(t, collision, byID, "identifier lookup takes precedence over another network's name")
	_, err = store.Find(t.Context(), "missing")
	assert.ErrorIs(t, err, ErrNotFound)

	for _, key := range []string{"id", "name", "stack"} {
		var present int
		require.NoError(t, db.Get(t.Context(), &present,
			"SELECT json_type(payload,'$.'||?) IS NOT NULL FROM networks WHERE id='id-b'", key))
		assert.Zero(t, present, "payload must not contain %q", key)
	}
}

func TestSQLStoreReplaceSnapshotIsAtomicAndSupportsEmpty(t *testing.T) {
	store, _ := newNetworkStore(t)
	keep := Info{ID: "keep", Name: "keep", Scope: "swarm"}
	require.NoError(t, store.ReplaceSnapshot(t.Context(), []Info{keep}))

	err := store.ReplaceSnapshot(t.Context(), []Info{
		{ID: "duplicate", Name: "one", Scope: "swarm"},
		{ID: "duplicate", Name: "two", Scope: "swarm"},
	})
	require.Error(t, err)
	all, readErr := store.ReadAll(t.Context(), Filter{})
	require.NoError(t, readErr)
	assert.Equal(t, []Info{keep}, all, "failed replacement must roll back")

	require.NoError(t, store.ReplaceSnapshot(t.Context(), nil))
	all, readErr = store.ReadAll(t.Context(), Filter{})
	require.NoError(t, readErr)
	assert.Empty(t, all)
}

func TestSQLStoreSupportsDuplicateNames(t *testing.T) {
	store, _ := newNetworkStore(t)
	first := Info{ID: "id-a", Name: "shared", Stack: "app", Scope: "swarm"}
	second := Info{ID: "id-b", Name: "shared", Stack: "infra", Scope: "swarm"}
	other := Info{ID: "id-c", Name: "unique", Scope: "swarm"}
	require.NoError(t, store.ReplaceSnapshot(t.Context(), []Info{second, other, first}))

	all, err := store.ReadAll(t.Context(), Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Info{first, second, other}, all)
	filtered, err := store.ReadAll(t.Context(), Filter{Stacks: []string{"app"}})
	require.NoError(t, err)
	assert.Equal(t, []Info{first}, filtered)

	for _, item := range []Info{first, second} {
		t.Run(item.ID, func(t *testing.T) {
			found, findErr := store.Find(t.Context(), item.ID)
			require.NoError(t, findErr)
			assert.Equal(t, item, found)
		})
	}
	_, err = store.Find(t.Context(), "shared")
	assert.ErrorIs(t, err, ErrAmbiguous)
	unique, err := store.Find(t.Context(), "unique")
	require.NoError(t, err)
	assert.Equal(t, other, unique)

	// An exact ID still takes precedence over multiple matching names.
	collision := Info{ID: "shared", Name: "zeta", Scope: "swarm"}
	require.NoError(t, store.ReplaceSnapshot(t.Context(), []Info{first, second, other, collision}))
	byID, err := store.Find(t.Context(), "shared")
	require.NoError(t, err)
	assert.Equal(t, collision, byID)
}
