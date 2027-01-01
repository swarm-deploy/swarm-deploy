package repository

import (
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestSQLStoreListAppliesAlertFiltersAndNewestOrdering(t *testing.T) {
	store := NewSQLStore(testutil.OpenSQLite(t))
	base := time.Date(2026, time.October, 11, 10, 0, 0, 0, time.UTC)
	alerts := []domain.Alert{
		{ID: "old-stack", Fingerprint: "old-stack", Kind: domain.AlertKindSyncFailed,
			ResourceType: domain.ResourceTypeStack, ResourceID: "api", Status: domain.AlertStatusOpen,
			OpenedAt: base, UpdatedAt: base},
		{ID: "new-stack", Fingerprint: "new-stack", Kind: domain.AlertKindSyncFailed,
			ResourceType: domain.ResourceTypeStack, ResourceID: "web", Status: domain.AlertStatusResolved,
			DeploymentID: "deployment-2", OpenedAt: base, UpdatedAt: base.Add(2 * time.Minute)},
		{ID: "node", Fingerprint: "node", Kind: domain.AlertKindNodeDisconnected,
			ResourceType: domain.ResourceTypeNode, ResourceID: "node-1", Status: domain.AlertStatusOpen,
			OpenedAt: base, UpdatedAt: base.Add(time.Minute)},
	}
	for _, alert := range alerts {
		require.NoError(t, store.Create(t.Context(), alert))
	}

	testCases := []struct {
		name   string
		filter domain.ListFilter
		want   []string
	}{
		{name: "all newest first", filter: domain.ListFilter{}, want: []string{"new-stack", "node", "old-stack"}},
		{name: "status", filter: domain.ListFilter{Status: domain.AlertStatusOpen}, want: []string{"node", "old-stack"}},
		{name: "kind", filter: domain.ListFilter{Kind: domain.AlertKindSyncFailed}, want: []string{"new-stack", "old-stack"}},
		{name: "resource type", filter: domain.ListFilter{ResourceType: domain.ResourceTypeNode}, want: []string{"node"}},
		{name: "resource id", filter: domain.ListFilter{ResourceID: "api"}, want: []string{"old-stack"}},
		{name: "deployment", filter: domain.ListFilter{DeploymentID: "deployment-2"}, want: []string{"new-stack"}},
		{name: "combined", filter: domain.ListFilter{Status: domain.AlertStatusResolved, Kind: domain.AlertKindSyncFailed,
			ResourceType: domain.ResourceTypeStack, ResourceID: "web"}, want: []string{"new-stack"}},
		{name: "limit", filter: domain.ListFilter{Limit: 1}, want: []string{"new-stack"}},
		{name: "empty", filter: domain.ListFilter{ResourceID: "missing"}, want: []string{}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			result, err := store.List(t.Context(), testCase.filter)
			require.NoError(t, err)
			ids := make([]string, 0, len(result))
			for _, alert := range result {
				ids = append(ids, alert.ID)
			}
			assert.Equal(t, testCase.want, ids)
		})
	}
}

func TestSQLStoreListLatestByOpeningTime(t *testing.T) {
	ctx := t.Context()
	store := NewSQLStore(testutil.OpenSQLite(t))
	filter := domain.ListFilter{OrderByOpenedAt: true, Limit: 1}
	latest, err := store.List(ctx, filter)
	require.NoError(t, err)
	require.Empty(t, latest)

	at := time.Date(2026, time.October, 11, 10, 0, 0, 0, time.UTC)
	for _, id := range []string{"b", "a"} {
		require.NoError(t, store.Create(ctx, domain.Alert{
			ID: id, Fingerprint: domain.SyncFailedFingerprint(id), Kind: domain.AlertKindSyncFailed,
			ResourceType: domain.ResourceTypeStack, ResourceID: id, Status: domain.AlertStatusOpen,
			OpenedAt: at, UpdatedAt: at,
		}))
	}
	require.NoError(t, store.Create(ctx, domain.Alert{
		ID: "recent-update", Fingerprint: "recent-update", Status: domain.AlertStatusOpen,
		Kind: domain.AlertKindSyncFailed, ResourceType: domain.ResourceTypeStack, ResourceID: "c",
		OpenedAt: at.Add(-time.Hour), UpdatedAt: at.Add(time.Hour),
	}))
	latest, err = store.List(ctx, filter)
	require.NoError(t, err)
	require.Len(t, latest, 1)
	assert.Equal(t, "a", latest[0].ID)
}

func TestSQLStoreRetainsOpenAlertsAndNewestResolvedAlerts(t *testing.T) {
	testCases := []struct {
		name                string
		resolved            int
		open                int
		closeFirst          bool
		createResolved      bool
		wantOpen            int
		wantResolved        int
		wantOldestHistoryID string
	}{
		{
			name: "close the first of 101 open alerts",
			open: 101, closeFirst: true, wantOpen: 100, wantResolved: 1,
		},
		{
			name:     "open and update alerts with a full history",
			resolved: 100, open: 20, wantOpen: 20, wantResolved: 100, wantOldestHistoryID: "history-000",
		},
		{
			name:     "close an open alert with a full history",
			resolved: 100, open: 20, closeFirst: true, wantOpen: 19, wantResolved: 100, wantOldestHistoryID: "history-001",
		},
		{
			name:     "create an already resolved alert with a full history",
			resolved: 100, open: 20, createResolved: true, wantOpen: 20, wantResolved: 100, wantOldestHistoryID: "history-001",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := NewSQLStore(testutil.OpenSQLite(t))
			base := time.Date(2026, time.October, 11, 10, 0, 0, 0, time.UTC)

			makeAlert := func(id string) domain.Alert {
				return domain.Alert{
					ID: id, Fingerprint: domain.SyncFailedFingerprint(id), Kind: domain.AlertKindSyncFailed,
					ResourceType: domain.ResourceTypeStack, ResourceID: id, Status: domain.AlertStatusOpen,
					OpenedAt: base, UpdatedAt: base, Occurrences: 1,
				}
			}
			resolve := func(alert domain.Alert, at time.Time) domain.Alert {
				alert.Status = domain.AlertStatusResolved
				alert.ResolvedAt = &at
				alert.UpdatedAt = at
				return alert
			}
			for i := range tc.resolved {
				id := fmt.Sprintf("history-%03d", i)
				alert := makeAlert(id)
				if i%2 == 0 {
					alert.Kind = domain.AlertKindNodeDisconnected
					alert.ResourceType = domain.ResourceTypeNode
					alert.Fingerprint = domain.NodeDisconnectedFingerprint(id)
				}
				// The two oldest records have the same resolution time and different kinds.
				require.NoError(t, store.Create(ctx, resolve(alert, base.Add(time.Duration(i/2)*time.Minute))))
			}

			var first domain.Alert
			for i := range tc.open {
				alert := makeAlert(fmt.Sprintf("active-%03d", i))
				require.NoError(t, store.Create(ctx, alert))
				alert.Occurrences++
				alert.UpdatedAt = base.Add(time.Hour)
				require.NoError(t, store.Update(ctx, alert))
				if i == 0 {
					first = alert
				}
			}

			if tc.closeFirst {
				require.NoError(t, store.Update(ctx, resolve(first, base.Add(2*time.Hour))))
				stored, err := store.Find(ctx, domain.FindFilter{ID: first.ID})
				require.NoError(t, err)
				require.NotNil(t, stored)
				assert.Equal(t, domain.AlertStatusResolved, stored.Status)
			}
			if tc.createResolved {
				require.NoError(t, store.Create(ctx, resolve(makeAlert("added"), base.Add(2*time.Hour))))
				retained, err := store.Find(ctx, domain.FindFilter{ID: "added"})
				require.NoError(t, err)
				require.NotNil(t, retained)
			}

			open, err := store.List(ctx, domain.ListFilter{Status: domain.AlertStatusOpen})
			require.NoError(t, err)
			require.Len(t, open, tc.wantOpen)
			for i, alert := range open {
				index := tc.open - tc.wantOpen + i
				assert.Equal(t, fmt.Sprintf("active-%03d", index), alert.ID)
				assert.EqualValues(t, 2, alert.Occurrences)
			}

			resolved, err := store.List(ctx, domain.ListFilter{Status: domain.AlertStatusResolved})
			require.NoError(t, err)
			require.Len(t, resolved, tc.wantResolved)
			if tc.wantOldestHistoryID != "" {
				retained, err := store.Find(ctx, domain.FindFilter{ID: tc.wantOldestHistoryID})
				require.NoError(t, err)
				require.NotNil(t, retained)
			}
			if tc.resolved == 100 && (tc.closeFirst || tc.createResolved) {
				missing, err := store.Find(ctx, domain.FindFilter{ID: "history-000"})
				require.NoError(t, err)
				require.Nil(t, missing)
			}
		})
	}
}

func TestSQLStoreIncrementFailureStreak(t *testing.T) {
	ctx := t.Context()
	store := NewSQLStore(testutil.OpenSQLite(t))
	for _, step := range []struct {
		fingerprint string
		want        uint64
	}{
		{fingerprint: "first", want: 1},
		{fingerprint: "first", want: 2},
		{fingerprint: "second", want: 1},
		{fingerprint: "first", want: 3},
	} {
		failures, err := store.IncrementFailureStreak(ctx, step.fingerprint)
		require.NoError(t, err)
		assert.Equal(t, step.want, failures, step.fingerprint)
	}
	require.NoError(t, store.ResetFailureStreak(ctx, "first"))
	failures, err := store.IncrementFailureStreak(ctx, "first")
	require.NoError(t, err)
	assert.EqualValues(t, 1, failures)
}

func TestSQLStorePersistsAndSynchronizesIndexedFields(t *testing.T) {
	db := testutil.OpenSQLite(t)
	store := NewSQLStore(db)
	now := time.Date(2026, time.October, 11, 10, 0, 0, 0, time.UTC)
	alert := domain.Alert{
		ID: "alert-1", Fingerprint: "sync_failed:stack:api", Kind: domain.AlertKindSyncFailed,
		ResourceType: domain.ResourceTypeStack, ResourceID: "api", Status: domain.AlertStatusOpen,
		Occurrences: 1, OpenedAt: now, UpdatedAt: now,
	}
	require.NoError(t, store.Create(t.Context(), alert))
	assertIndexedFields(t, db, alert)

	alert.Kind = domain.AlertKindNodeDisconnected
	alert.ResourceType = domain.ResourceTypeNode
	alert.ResourceID = "node-1"
	alert.DeploymentID = "deployment-1"
	alert.UpdatedAt = now.Add(time.Minute)
	require.NoError(t, store.Update(t.Context(), alert))
	assertIndexedFields(t, db, alert)

	resolvedAt := now.Add(2 * time.Minute)
	alert.Status = domain.AlertStatusResolved
	alert.UpdatedAt = resolvedAt
	alert.ResolvedAt = &resolvedAt
	require.NoError(t, store.Update(t.Context(), alert))
	assertIndexedFields(t, db, alert)

	resolved, err := store.Find(t.Context(), domain.FindFilter{ID: alert.ID})
	require.NoError(t, err)
	require.NotNil(t, resolved)
	assert.Equal(t, alert.Kind, resolved.Kind)
	assert.Equal(t, alert.ResourceType, resolved.ResourceType)
	assert.Equal(t, alert.ResourceID, resolved.ResourceID)
	assert.Equal(t, now, resolved.OpenedAt, "repeated updates must preserve the incident opening time")
	assert.Equal(t, alert.DeploymentID, resolved.DeploymentID)
}

func TestSQLStoreRejectsOpenedAtChangeAtomically(t *testing.T) {
	db := testutil.OpenSQLite(t)
	store := NewSQLStore(db)
	openedAt := time.Date(2026, time.October, 11, 10, 0, 0, 0, time.UTC)
	alert := domain.Alert{
		ID: "immutable-opened-at", Fingerprint: "sync_failed:stack:api", Kind: domain.AlertKindSyncFailed,
		ResourceType: domain.ResourceTypeStack, ResourceID: "api", Status: domain.AlertStatusOpen,
		Occurrences: 1, OpenedAt: openedAt, UpdatedAt: openedAt,
	}
	require.NoError(t, store.Create(t.Context(), alert))

	alert.UpdatedAt = openedAt.Add(time.Minute)
	alert.Occurrences++
	require.NoError(t, store.Update(t.Context(), alert), "the original opening time must be accepted")
	before, err := store.Find(t.Context(), domain.FindFilter{ID: alert.ID})
	require.NoError(t, err)
	require.NotNil(t, before)

	changed := *before
	changed.OpenedAt = openedAt.Add(time.Second)
	changed.UpdatedAt = openedAt.Add(2 * time.Minute)
	changed.ResourceID = "changed-resource"
	changed.DeploymentID = "changed-deployment"
	require.ErrorIs(t, store.Update(t.Context(), changed), domain.ErrAlertOpenedAtChanged)

	after, err := store.Find(t.Context(), domain.FindFilter{ID: alert.ID})
	require.NoError(t, err)
	require.NotNil(t, after)
	assert.Equal(t, before, after, "a rejected update must not modify columns or payload")
	assertIndexedFields(t, db, *before)
}

func TestAlertIndexesSupportFiltering(t *testing.T) {
	db := testutil.OpenSQLite(t)
	testCases := []struct {
		name      string
		query     string
		wantIndex string
	}{
		{
			name:      "deployment correlation",
			query:     `SELECT payload FROM alerts WHERE deployment_id='deployment-1'`,
			wantIndex: "idx_alert_deployment_updated",
		},
		{
			name:      "open alerts newest first",
			query:     `SELECT payload FROM alerts WHERE status='open'`,
			wantIndex: "idx_alert_status_updated",
		},
		{
			name:      "kind",
			query:     `SELECT payload FROM alerts WHERE kind='sync_failed'`,
			wantIndex: "idx_alert_kind_status_updated",
		},
		{
			name:      "resource",
			query:     `SELECT payload FROM alerts WHERE resource_type='stack' AND resource_id='api'`,
			wantIndex: "idx_alert_resource_status_updated",
		},
		{
			name: "open resource",
			query: `SELECT payload FROM alerts WHERE resource_type='stack' AND resource_id='api'
				AND status='open'`,
			wantIndex: "idx_alert_resource_status_updated",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			plan := explainQueryPlan(t, db, testCase.query)
			assert.Contains(t, plan, testCase.wantIndex)
		})
	}
}

func TestAlertIndexesOrderingCoverage(t *testing.T) {
	db := testutil.OpenSQLite(t)
	testCases := []struct {
		name          string
		query         string
		coversSorting bool
	}{
		{name: "deployment", query: `SELECT payload FROM alerts WHERE deployment_id='deployment-1'
			ORDER BY updated_at DESC,id`, coversSorting: true},
		{name: "status", query: `SELECT payload FROM alerts WHERE status='open'
			ORDER BY updated_at DESC,id`, coversSorting: true},
		{name: "kind without status", query: `SELECT payload FROM alerts WHERE kind='sync_failed'
			ORDER BY updated_at DESC,id`, coversSorting: false},
		{name: "resource without status", query: `SELECT payload FROM alerts
			WHERE resource_type='stack' AND resource_id='api' ORDER BY updated_at DESC,id`, coversSorting: false},
		{name: "open resource", query: `SELECT payload FROM alerts
			WHERE resource_type='stack' AND resource_id='api' AND status='open'
			ORDER BY updated_at DESC,id`, coversSorting: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			plan := explainQueryPlan(t, db, testCase.query)
			if testCase.coversSorting {
				assert.NotContains(t, plan, "USE TEMP B-TREE FOR ORDER BY")
				return
			}
			assert.Contains(t, plan, "USE TEMP B-TREE FOR ORDER BY")
		})
	}
}

func explainQueryPlan(t *testing.T, db storage.Database, query string) string {
	t.Helper()
	var rows []struct {
		ID     int    `db:"id"`
		Parent int    `db:"parent"`
		Unused int    `db:"notused"`
		Detail string `db:"detail"`
	}
	require.NoError(t, db.Select(t.Context(), &rows, "EXPLAIN QUERY PLAN "+query))
	var plan strings.Builder
	for _, row := range rows {
		plan.WriteString(row.Detail)
		plan.WriteByte('\n')
	}
	return plan.String()
}

func assertIndexedFields(t *testing.T, db storage.Database, alert domain.Alert) {
	t.Helper()
	var row struct {
		Kind         domain.AlertKind    `db:"kind"`
		ResourceType domain.ResourceType `db:"resource_type"`
		ResourceID   string              `db:"resource_id"`
		DeploymentID sql.NullString      `db:"deployment_id"`
		OpenedAt     time.Time           `db:"opened_at"`
		Payload      string              `db:"payload"`
	}
	require.NoError(t, db.Get(t.Context(), &row,
		"SELECT kind,resource_type,resource_id,deployment_id,opened_at,payload FROM alerts WHERE id=?", alert.ID))
	assert.Equal(t, alert.Kind, row.Kind)
	assert.Equal(t, alert.ResourceType, row.ResourceType)
	assert.Equal(t, alert.ResourceID, row.ResourceID)
	assert.Equal(t, alert.DeploymentID, row.DeploymentID.String)
	assert.Equal(t, alert.OpenedAt.UTC(), row.OpenedAt.UTC())
	var persisted map[string]any
	require.NoError(t, json.Unmarshal([]byte(row.Payload), &persisted))
	for _, field := range []string{"id", "fingerprint", "kind", "resourceType", "resourceId",
		"deploymentId", "status", "openedAt", "updatedAt", "resolvedAt"} {
		assert.NotContains(t, persisted, field, "SQL column %q must not repeat in JSON", field)
	}
	stored, err := NewSQLStore(db).Find(t.Context(), domain.FindFilter{ID: alert.ID})
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, &alert, stored)
}

func TestAlertStorageColumnPayloadSeparationAndNullableFields(t *testing.T) {
	db := testutil.OpenSQLite(t)
	store := NewSQLStore(db)
	now := time.Date(2026, 10, 12, 11, 12, 13, 123, time.UTC)
	alert := domain.Alert{
		ID: "alert-one", Fingerprint: "fp", Kind: domain.AlertKindSyncFailed,
		ResourceType: domain.ResourceTypeStack, ResourceID: "app", Status: domain.AlertStatusOpen,
		Title: "Failed", Message: "Docker API rejected the update", Occurrences: 1,
		OpenedAt: now, UpdatedAt: now,
	}
	require.NoError(t, store.Create(t.Context(), alert))
	var rawRow struct {
		Raw          string         `db:"payload"`
		DeploymentID sql.NullString `db:"deployment_id"`
		ResolvedAt   sql.NullTime   `db:"resolved_at"`
	}
	require.NoError(t, db.Get(t.Context(), &rawRow,
		"SELECT payload,deployment_id,resolved_at FROM alerts WHERE id=?", alert.ID))
	assert.False(t, rawRow.DeploymentID.Valid)
	assert.False(t, rawRow.ResolvedAt.Valid)
	assert.JSONEq(t, `{"title":"Failed","message":"Docker API rejected the update",
		"occurrences":1,"openEventId":"","latestEventId":""}`, rawRow.Raw)
	got, err := store.Find(t.Context(), domain.FindFilter{ID: alert.ID})
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, &alert, got)

	resolved := now.Add(time.Minute)
	alert.Status = domain.AlertStatusResolved
	alert.UpdatedAt = resolved
	alert.ResolvedAt = &resolved
	alert.DeploymentID = "deploy-one"
	alert.Resolution = &domain.AlertResolution{Reason: domain.ResolutionReasonRecovered,
		Message: "Recovered", EventID: "event-one"}
	require.NoError(t, store.Update(t.Context(), alert))
	got, err = store.Find(t.Context(), domain.FindFilter{ID: alert.ID})
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, &alert, got)
	assertIndexedFields(t, db, alert)
}

func TestAlertFilterMatchesExactServiceNamesAcrossStacks(t *testing.T) {
	ctx := t.Context()
	store := NewSQLStore(testutil.OpenSQLite(t))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, resource := range []string{"a_b", "prod/a_b", "prod/axb", "prod/a_b2"} {
		require.NoError(t, store.Create(ctx, domain.Alert{
			ID: resource, Fingerprint: resource, Kind: domain.AlertKindServiceDrift, Status: domain.AlertStatusOpen,
			ResourceType: domain.ResourceTypeService, ResourceID: resource, OpenedAt: now, UpdatedAt: now,
		}))
	}
	filter := domain.ListFilter{ServiceName: "a_b"}
	matches, err := store.List(ctx, filter)
	require.NoError(t, err)
	require.Len(t, matches, 2)
	assert.Equal(t, "a_b", matches[0].ID)
	assert.Equal(t, "prod/a_b", matches[1].ID)
	filter.Limit = 1
	matches, err = store.List(ctx, filter)
	require.NoError(t, err)
	require.Len(t, matches, 1)
	assert.Equal(t, "a_b", matches[0].ID)
}

func TestAlertFindDistinguishesOccurrencesByStatus(t *testing.T) {
	ctx := t.Context()
	store := NewSQLStore(testutil.OpenSQLite(t))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	alert := domain.Alert{
		ID: "first", Fingerprint: "drift", Kind: domain.AlertKindServiceDrift, Status: domain.AlertStatusResolved,
		ResourceType: domain.ResourceTypeService, ResourceID: "prod/api", OpenedAt: now, UpdatedAt: now,
	}
	require.NoError(t, store.Create(ctx, alert))
	alert.ID = "second"
	alert.Status = domain.AlertStatusOpen
	require.NoError(t, store.Create(ctx, alert))

	missing, err := store.Find(ctx, domain.FindFilter{Status: domain.AlertStatusOpen})
	require.NoError(t, err)
	assert.Nil(t, missing, "status alone is not a lookup key")
	filter := domain.FindFilter{Fingerprint: alert.Fingerprint}
	_, err = store.Find(ctx, filter)
	require.ErrorContains(t, err, "ambiguous")
	filter.Status = domain.AlertStatusOpen
	match, err := store.Find(ctx, filter)
	require.NoError(t, err)
	require.NotNil(t, match)
	assert.Equal(t, alert.ID, match.ID)
}
