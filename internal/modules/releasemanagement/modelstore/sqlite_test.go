package modelstore

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	releasemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement/model"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestProjectMaintainsReleaseIdentityLinksAndReplayOrder(t *testing.T) {
	store := NewSQLStore(testutil.OpenSQLite(t))
	firstAt := time.Date(2026, time.November, 1, 10, 0, 0, 0, time.UTC)
	first := projectRelease(t, store, projection("prod", "api", "deploy-1", "alice", "first", firstAt))
	second := projectRelease(t, store, projection("prod", "api", "deploy-2", "bob", "second", firstAt.Add(time.Hour)))
	assert.Equal(t, first.ID, second.ID)
	assert.Equal(t, first.CreatedAt, second.CreatedAt)
	assert.Equal(t, "bob", second.Author)
	assert.Equal(t, "second", second.Body)

	replayed := projectRelease(t, store, projection("prod", "api", "deploy-1", "old", "old", firstAt))
	assert.Equal(t, "bob", replayed.Author, "older replay must not regress release metadata")
	assert.Equal(t, "second", replayed.Body)
	assert.Equal(t, firstAt.Add(time.Hour), replayed.UpdatedAt)
	assert.Equal(t, []string{"deploy-1", "deploy-2"}, mustDeploymentIDs(t, store, first.ID))

	otherService := projectRelease(t, store, projection("prod", "worker", "deploy-2", "alice", "worker", firstAt))
	otherStack := projectRelease(t, store, projection("stage", "api", "deploy-3", "alice", "stage", firstAt))
	assert.NotEqual(t, first.ID, otherService.ID)
	assert.NotEqual(t, first.ID, otherStack.ID)

	linked, err := store.ByDeployment(t.Context(), "deploy-2")
	require.NoError(t, err)
	require.Len(t, linked, 2)
	assert.ElementsMatch(t, []string{"api", "worker"}, []string{linked[0].ServiceName, linked[1].ServiceName})
}

func TestReleaseListFiltersAndStableCursor(t *testing.T) {
	store := NewSQLStore(testutil.OpenSQLite(t))
	at := time.Date(2026, time.November, 2, 10, 0, 0, 0, time.UTC)
	for _, item := range []releasemodel.Projection{
		projection("prod", "api", "deploy-1", "a", "one", at),
		projection("prod", "worker", "deploy-1", "b", "two", at),
		projection("stage", "api", "deploy-2", "c", "three", at),
	} {
		projectRelease(t, store, item)
	}

	first, err := store.List(t.Context(), releasemodel.ListFilter{Limit: 2})
	require.NoError(t, err)
	require.Len(t, first.Releases, 2)
	require.NotEmpty(t, first.NextCursor)
	second, err := store.List(t.Context(), releasemodel.ListFilter{Limit: 2, Cursor: first.NextCursor})
	require.NoError(t, err)
	require.Len(t, second.Releases, 1)
	ids := []string{first.Releases[0].ID, first.Releases[1].ID, second.Releases[0].ID}
	assert.Len(t, map[string]struct{}{ids[0]: {}, ids[1]: {}, ids[2]: {}}, 3)

	filtered, err := store.List(t.Context(), releasemodel.ListFilter{
		StackName: "prod", ServiceName: "api", DeploymentID: "deploy-1", Limit: 10,
	})
	require.NoError(t, err)
	require.Len(t, filtered.Releases, 1)
	assert.Equal(t, "prod", filtered.Releases[0].StackName)
	assert.Equal(t, "api", filtered.Releases[0].ServiceName)

	_, err = store.List(t.Context(), releasemodel.ListFilter{Cursor: "invalid"})
	assert.ErrorIs(t, err, ErrInvalidCursor)
	_, err = store.Get(t.Context(), "missing")
	assert.ErrorIs(t, err, ErrNotFound)
}

func projection(stack, service, deployment, author, body string, at time.Time) releasemodel.Projection {
	return releasemodel.Projection{
		Release: releasemodel.Release{
			StackName: stack, ServiceName: service, Source: "github",
			ExternalID: "org/app@1", Author: author, Body: body,
		},
		DeploymentID: deployment,
		ObservedAt:   at,
	}
}

func projectRelease(t *testing.T, store *SQLStore, value releasemodel.Projection) releasemodel.Release {
	t.Helper()
	release, err := store.Project(t.Context(), value)
	require.NoError(t, err)
	return release
}

func mustDeploymentIDs(t *testing.T, store *SQLStore, releaseID string) []string {
	t.Helper()
	ids, err := store.DeploymentIDs(t.Context(), releaseID)
	require.NoError(t, err)
	return ids
}
