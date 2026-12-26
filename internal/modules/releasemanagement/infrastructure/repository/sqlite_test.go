package repository

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	releasemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestProjectMaintainsReleaseIdentityLinksAndReplayOrder(t *testing.T) {
	store := NewSQLStore(testutil.OpenSQLite(t))
	firstAt := time.Date(2026, time.November, 1, 10, 0, 0, 0, time.UTC)
	first := projectRelease(t, store, projection("prod", "api", "deploy-1", "alice", "first", firstAt))
	update := projection("prod", "api", "deploy-2", "bob", "second", firstAt.Add(time.Hour))
	update.Release.Revision = "abc1234"
	second := projectRelease(t, store, update)
	assert.Equal(t, first.ID, second.ID)
	assert.Equal(t, first.CreatedAt, second.CreatedAt)
	assert.Equal(t, "bob", second.Author)
	assert.Equal(t, "second", second.Body)

	replayed := projectRelease(t, store, projection("prod", "api", "deploy-1", "old", "old", firstAt))
	assert.Equal(t, "bob", replayed.Author, "older replay must not regress release metadata")
	assert.Equal(t, "second", replayed.Body)
	assert.Equal(t, "abc1234", replayed.Revision)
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

func TestDeploymentIDsLimitsNewestLinksInRepositoryQuery(t *testing.T) {
	store := NewSQLStore(testutil.OpenSQLite(t))
	at := time.Date(2026, time.November, 3, 10, 0, 0, 0, time.UTC)
	release := projectRelease(t, store, projection("prod", "api", "deploy-1", "a", "one", at))
	projectRelease(t, store, projection("prod", "api", "deploy-2", "a", "two", at.Add(time.Minute)))
	for _, deploymentID := range []string{"deploy-3", "deploy-4", "deploy-5"} {
		projectRelease(t, store, projection("prod", "api", deploymentID, "a", deploymentID, at.Add(2*time.Minute)))
	}

	limited, err := store.DeploymentIDs(t.Context(), release.ID, 3)
	require.NoError(t, err)
	assert.Equal(t, []string{"deploy-5", "deploy-4", "deploy-3"}, limited)

	all, err := store.DeploymentIDs(t.Context(), release.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"deploy-1", "deploy-2", "deploy-3", "deploy-4", "deploy-5"}, all)

	short := projectRelease(t, store, projection("prod", "worker", "deploy-1", "a", "one", at))
	projectRelease(t, store, projection("prod", "worker", "deploy-2", "a", "two", at.Add(time.Minute)))
	shortIDs, err := store.DeploymentIDs(t.Context(), short.ID, 3)
	require.NoError(t, err)
	assert.Equal(t, []string{"deploy-2", "deploy-1"}, shortIDs)
}

func TestDeploymentIDsLimitIsAppliedBySQL(t *testing.T) {
	db := storage.NewMockDatabase(gomock.NewController(t))
	db.EXPECT().Dialect().Return(goqu.Dialect("sqlite3"))
	db.EXPECT().Select(
		gomock.Any(), gomock.Any(), gomock.Cond(func(query string) bool {
			return strings.Contains(query, "ORDER BY `linked_at` DESC, `deployment_id` DESC LIMIT ?")
		}), "release-1", gomock.Any(),
	).DoAndReturn(func(_ context.Context, dest any, _ string, _ ...any) error {
		*dest.(*[]string) = []string{"deploy-5", "deploy-4", "deploy-3"}
		return nil
	})

	ids, err := NewSQLStore(db).DeploymentIDs(t.Context(), "release-1", 3)
	require.NoError(t, err)
	assert.Equal(t, []string{"deploy-5", "deploy-4", "deploy-3"}, ids)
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
	ids, err := store.DeploymentIDs(t.Context(), releaseID, 0)
	require.NoError(t, err)
	return ids
}
