package repository

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/stype"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestServiceStorePhysicalContentAndRoundTrip(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)

	empty, err := store.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	assert.Empty(t, empty)
	missing, err := store.Find(t.Context(), domain.FindFilter{Stack: "s", Name: "missing"})
	require.NoError(t, err)
	assert.Nil(t, missing)

	full := domain.Info{
		DockerID: "web-id", FullName: "app_web",
		Metadata:    domain.Metadata{Description: "d", RepositoryURL: "https://x"},
		Managed:     true,
		Name:        "web",
		Stack:       "app",
		Image:       "nginx:1",
		Environment: map[string]string{"A": "b"},
		Spec:        swarm.ServiceSpec{Image: "nginx:1", Mode: "replicated", Replicas: 2},
	}
	other := domain.Info{Managed: true, Name: "api", Stack: "app"}
	foreign := domain.Info{Managed: true, Name: "db", Stack: "zzz"}
	require.NoError(t, store.ReplaceStack(t.Context(), "zzz", []domain.Info{foreign}))
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{full, other}))

	all, err := store.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	assert.Equal(t, []domain.Info{other, full, foreign}, all, "sorted by stack/name")
	got, err := store.Find(t.Context(), domain.FindFilter{Stack: "app", Name: "web"})
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, full, *got)
	byID, err := store.Find(t.Context(), domain.FindFilter{DockerID: "web-id"})
	require.NoError(t, err)
	require.NotNil(t, byID)
	assert.Equal(t, full, *byID)
	for _, id := range []string{"", "web", "app_web", "web-i"} {
		missing, err = store.Find(t.Context(), domain.FindFilter{DockerID: id})
		require.NoError(t, err)
		assert.Nil(t, missing, "unexpected match for %q", id)
	}

	var row struct {
		Stack       string `db:"stack"`
		Name        string `db:"name"`
		DockerID    string `db:"docker_id"`
		HasDockerID int    `db:"has_docker_id"`
		HasStack    int    `db:"has_stack"`
		HasName     int    `db:"has_name"`
		HasManaged  int    `db:"has_managed"`
	}
	require.NoError(t, db.Get(t.Context(), &row, `SELECT stack,name,docker_id,
		json_type(payload,'$.docker_id') IS NOT NULL AS has_docker_id,
		json_type(payload,'$.stack') IS NOT NULL AS has_stack,
		json_type(payload,'$.name') IS NOT NULL AS has_name,
		json_type(payload,'$.managed') IS NOT NULL AS has_managed
		FROM services WHERE stack='app' AND name='web'`))
	assert.Equal(t, "app", row.Stack)
	assert.Equal(t, "web", row.Name)
	assert.Equal(t, "web-id", row.DockerID)
	assert.Zero(t, row.HasDockerID)
	assert.Zero(t, row.HasStack)
	assert.Zero(t, row.HasName)
	assert.Zero(t, row.HasManaged)

	// replacing one stack leaves others intact and empty replacement removes the stack.
	require.NoError(t, store.ReplaceStack(t.Context(), "app", nil))
	all, err = store.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	assert.Equal(t, []domain.Info{foreign}, all)
}

func TestServiceStoreDockerIDOnlyChange(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	snapshot := []domain.Info{{Stack: "app", Name: "api", DockerID: "original"}}
	_, err = store.ReplaceUnmanagedSnapshot(ctx, snapshot)
	require.NoError(t, err)
	snapshot[0].DockerID = "recreated"
	changed, err := store.ReplaceUnmanagedSnapshot(ctx, snapshot)
	require.NoError(t, err)
	require.True(t, changed)
	original, err := store.Find(ctx, domain.FindFilter{DockerID: "original"})
	require.NoError(t, err)
	assert.Nil(t, original)
	got, err := store.Find(ctx, domain.FindFilter{DockerID: "recreated"})
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, snapshot[0], *got)

	changed, err = store.ReplaceStackOnce(ctx, "adopt", "app", snapshot)
	require.NoError(t, err)
	require.True(t, changed)
	snapshot[0].DockerID = "redeployed"
	changed, err = store.ReplaceStackOnce(ctx, "redeploy", "app", snapshot)
	require.NoError(t, err)
	require.True(t, changed)
	changed, err = store.ReplaceStackOnce(ctx, "unchanged", "app", snapshot)
	require.NoError(t, err)
	assert.False(t, changed)
	got, err = store.Find(ctx, domain.FindFilter{DockerID: "redeployed"})
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.True(t, got.Managed)
	assert.Equal(t, "redeployed", got.DockerID)
}

func TestServiceStoreReplaceStackRollsBack(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	keep := domain.Info{Managed: true, Name: "web", Stack: "app", Image: "i"}
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{keep}))

	require.Error(t, store.ReplaceStack(t.Context(), "app", []domain.Info{{Name: "x"}, {Name: ""}}))
	require.Error(t, store.ReplaceStack(t.Context(), "app", []domain.Info{{Name: "x"}, {Name: "x"}}))
	all, err := store.List(t.Context(), domain.ListFilter{})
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
	stored, err := store.Find(t.Context(), domain.FindFilter{Stack: "app", Name: "api"})
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, "api:1", stored.Image)
}

func TestServiceStoreReplaceStackOnceRollsBackReceiptAndCatalog(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	keep := domain.Info{Managed: true, Name: "old", Stack: "app"}
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{keep}))

	accepted, err := store.ReplaceStackOnce(t.Context(), "deploy-success", "app", []domain.Info{{Name: ""}})
	require.Error(t, err)
	assert.False(t, accepted)
	all, readErr := store.List(t.Context(), domain.ListFilter{})
	require.NoError(t, readErr)
	assert.Equal(t, []domain.Info{keep}, all)

	accepted, err = store.ReplaceStackOnce(t.Context(), "deploy-success", "app", []domain.Info{{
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
	old := []domain.Info{{Stack: "old", Name: "stale"}}
	_, err = store.ReplaceUnmanagedSnapshot(t.Context(), old)
	require.NoError(t, err)
	for _, invalid := range [][]domain.Info{
		{{Stack: "app", Name: "api"}, {Name: ""}},
		{{Stack: "app", Name: "api"}, {Stack: "app", Name: "api"}},
	} {
		changed, replaceErr := store.ReplaceUnmanagedSnapshot(t.Context(), invalid)
		require.Error(t, replaceErr)
		assert.False(t, changed)
		all, readErr := store.List(t.Context(), domain.ListFilter{})
		require.NoError(t, readErr)
		assert.Equal(t, old, all)
	}
	next := []domain.Info{{Stack: "app", Name: "api", DockerID: "1", FullName: "app_api"},
		{Name: "standalone", DockerID: "2", FullName: "standalone"}}
	changed, err := store.ReplaceUnmanagedSnapshot(t.Context(), next)
	require.NoError(t, err)
	assert.True(t, changed)
	next[0], next[1] = next[1], next[0]
	changed, err = store.ReplaceUnmanagedSnapshot(t.Context(), next)
	require.NoError(t, err)
	assert.False(t, changed)
	all, err := store.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	assert.Equal(t, next, all)
	changed, err = store.ReplaceUnmanagedSnapshot(t.Context(), nil)
	require.NoError(t, err)
	assert.True(t, changed)
	changed, err = store.ReplaceUnmanagedSnapshot(t.Context(), []domain.Info{})
	require.NoError(t, err)
	assert.False(t, changed)
}

func TestReplaceUnmanagedSnapshotMovesServiceOnNamespaceChange(t *testing.T) {
	ctx := t.Context()
	store := NewSQLStore(testutil.OpenSQLite(t))
	original := domain.Info{Stack: "prod", Name: "api", FullName: "prod_api", DockerID: "api-id"}
	_, err := store.ReplaceUnmanagedSnapshot(ctx, []domain.Info{original})
	require.NoError(t, err)

	moved := domain.Info{Stack: "other", Name: "prod_api", FullName: "prod_api", DockerID: "api-id"}
	changed, err := store.ReplaceUnmanagedSnapshot(ctx, []domain.Info{moved})
	require.NoError(t, err)
	assert.True(t, changed)
	all, err := store.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	assert.Equal(t, []domain.Info{moved}, all)

	changed, err = store.ReplaceUnmanagedSnapshot(ctx, []domain.Info{moved})
	require.NoError(t, err)
	assert.False(t, changed)
}

func TestServiceStoreDecodesLegacyPayload(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec(t.Context(), `INSERT INTO services (stack,name,payload) VALUES ('app','api','{"image":"nginx:1"}')`)
	require.NoError(t, err)
	info, err := NewSQLStore(db).Find(t.Context(), domain.FindFilter{Stack: "app", Name: "api"})
	require.NoError(t, err)
	require.NotNil(t, info)
	assert.Equal(t, "nginx:1", info.Image)
	assert.Empty(t, info.DockerID)
	assert.False(t, info.Managed)
}

func TestCatalogWritesRespectOwnership(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	managed := domain.Info{Managed: true, Stack: "app", Name: "managed", Image: "gitops:1"}
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{managed}))
	external := domain.Info{Stack: "app", Name: "external", Image: "external:1"}
	gone := domain.Info{Stack: "app", Name: "gone"}
	changed, err := store.ReplaceUnmanagedSnapshot(t.Context(), []domain.Info{external, gone})
	require.NoError(t, err)
	assert.True(t, changed)
	external.Image = "external:2"
	// Even a conflicting observation with a Docker managed label cannot replace a GitOps row.
	conflict := managed
	conflict.Image, conflict.Managed = "stale:1", false
	added := domain.Info{Name: "standalone", DockerID: "docker-id", FullName: "standalone"}
	changed, err = store.ReplaceUnmanagedSnapshot(t.Context(), []domain.Info{conflict, external, added})
	require.NoError(t, err)
	assert.True(t, changed)
	all, err := store.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	assert.Equal(t, []domain.Info{added, external, managed}, all)
	var owner string
	require.NoError(t, db.Get(t.Context(), &owner, "SELECT managed_by FROM services WHERE name='managed'"))
	assert.Equal(t, "gitops", owner)
	var externalCount int
	require.NoError(t, db.Get(t.Context(), &externalCount, "SELECT count(*) FROM services WHERE managed_by IS NULL"))
	assert.Equal(t, 2, externalCount, "Docker managed labels do not determine catalog ownership")

	// Deployment adopts one external row, removes stale managed rows and leaves its external neighbor.
	deployment := external
	deployment.Image = "gitops:2"
	deployment.Managed = true
	changed, err = store.ReplaceStackOnce(t.Context(), "deployment", "app", []domain.Info{deployment})
	require.NoError(t, err)
	assert.True(t, changed)
	require.NoError(t, db.Get(t.Context(), &owner, "SELECT managed_by FROM services WHERE name='external'"))
	assert.Equal(t, "gitops", owner)
	changed, err = store.ReplaceUnmanagedSnapshot(t.Context(), []domain.Info{external, added})
	require.NoError(t, err)
	assert.False(t, changed, "bootstrap must skip the newly adopted row")
	all, err = store.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	assert.Equal(t, []domain.Info{added, deployment}, all)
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
			items, err := store.List(t.Context(), domain.ListFilter{Stacks: []string{stack}})
			require.NoError(t, err)
			exists, err := store.Exists(t.Context(), domain.ExistsFilter{Stack: stack})
			require.NoError(t, err)
			if stack == "missing" || stack == "ap" || stack == "APP" {
				assert.Equal(t, []domain.Info{}, items)
				assert.False(t, exists)
			} else {
				assert.Equal(t, []domain.Info{{Managed: true, Name: "a", Stack: stack}, {Managed: true, Name: "z", Stack: stack}}, items)
				assert.True(t, exists)
			}
		})
	}
	exists, err := store.Exists(t.Context(), domain.ExistsFilter{Stack: ""})
	require.NoError(t, err)
	assert.True(t, exists, "an explicit empty stack selects unstacked services")
	// Existence must not decode payloads, even for a damaged catalog row.
	_, err = db.Exec(t.Context(), `UPDATE services SET payload = '"invalid"' WHERE stack = 'app'`)
	require.NoError(t, err)
	exists, err = store.Exists(t.Context(), domain.ExistsFilter{Stack: "app"})
	require.NoError(t, err)
	assert.True(t, exists)
	_, err = store.List(t.Context(), domain.ListFilter{Stacks: []string{"app"}})
	require.Error(t, err)
}

func TestServiceStoreStackReadErrors(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	store := NewSQLStore(db)
	require.NoError(t, db.Close())
	_, err = store.List(t.Context(), domain.ListFilter{Stacks: []string{"app"}})
	require.Error(t, err)
	exists, err := store.Exists(t.Context(), domain.ExistsFilter{Stack: "app"})
	require.Error(t, err)
	assert.False(t, exists)
}

func TestServiceStoreManagedComesFromOwnership(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := NewSQLStore(db)
	for _, tc := range []struct {
		name    string
		owner   any
		payload string
		managed bool
	}{
		{"legacy", "gitops", `{"image":"api:1"}`, true},
		{"gitops", "gitops", `{"managed":false,"spec":{"labels":{"org.swarm-deploy.service.managed":"false"}}}`, true},
		{"external", nil, `{"managed":true,"spec":{"labels":{"org.swarm-deploy.service.managed":"true"}}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := db.Exec(t.Context(), "INSERT INTO services(stack,name,payload,managed_by) VALUES(?,?,?,?)", tc.name, "api", tc.payload, tc.owner)
			require.NoError(t, err)
			info, err := store.Find(t.Context(), domain.FindFilter{Stack: tc.name, Name: "api"})
			require.NoError(t, err)
			require.NotNil(t, info)
			assert.Equal(t, tc.managed, info.Managed)
			items, err := store.List(t.Context(), domain.ListFilter{Stacks: []string{tc.name}})
			require.NoError(t, err)
			assert.Equal(t, []domain.Info{*info}, items)
		})
	}
	items, err := store.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, items, 3)
	assert.False(t, items[0].Managed)
	assert.True(t, items[1].Managed)
	assert.True(t, items[2].Managed)
}

func TestServiceFiltersKeepSameNameServicesDistinct(t *testing.T) {
	ctx := t.Context()
	store := NewSQLStore(testutil.OpenSQLite(t))
	for _, stack := range []string{"a", "b", "c"} {
		require.NoError(t, store.ReplaceStack(ctx, stack, []domain.Info{
			{Stack: stack, Name: "db", DockerID: stack + "-id", Metadata: domain.Metadata{Type: stype.Database}},
			{Stack: stack, Name: "api", Metadata: domain.Metadata{Type: stype.Application}},
		}))
	}
	filter := domain.ListFilter{Stacks: []string{"c", "a"}, Type: stype.Database}
	items, err := store.List(ctx, filter)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "a-id", items[0].DockerID)
	assert.Equal(t, "c-id", items[1].DockerID)

	item, err := store.Find(ctx, domain.FindFilter{Name: "db"})
	require.NoError(t, err)
	assert.Nil(t, item, "an empty stack must not match services in other stacks")
	require.NoError(t, store.ReplaceStack(ctx, "", []domain.Info{{Name: "db", DockerID: "standalone"}}))
	item, err = store.Find(ctx, domain.FindFilter{Name: "db"})
	require.NoError(t, err)
	require.NotNil(t, item)
	assert.Equal(t, "standalone", item.DockerID)

	items, err = store.List(ctx, domain.ListFilter{Name: "db"})
	require.NoError(t, err)
	require.Len(t, items, 4)
	found, err := store.Exists(ctx, domain.ExistsFilter{Stack: "b", Name: "missing"})
	require.NoError(t, err)
	assert.False(t, found)
	item, err = store.Find(ctx, domain.FindFilter{Stack: "a", Name: "db", DockerID: "b-id"})
	require.NoError(t, err)
	assert.Nil(t, item)
}
