package tools

import (
	"encoding/json/v2"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestAlertListReportsTruncationAndFindsOlderIncidentByKind(t *testing.T) {
	store := alertrepository.NewSQLStore(testutil.OpenSQLite(t))
	now := time.Date(2026, time.October, 11, 12, 0, 0, 0, time.UTC)
	for i := range defaultAlertLimit + 1 {
		kind := alertdomain.AlertKindGitRepositoryUnavailable
		if i == 0 {
			kind = alertdomain.AlertKindSyncFailed
		}
		require.NoError(t, store.Create(t.Context(), alertdomain.Alert{
			ID: fmt.Sprint(i), Fingerprint: fmt.Sprint(i), Kind: kind,
			ResourceType: alertdomain.ResourceTypeStack, ResourceID: "api", Status: alertdomain.AlertStatusOpen,
			Title: "Failure", Occurrences: 1, OpenedAt: now, UpdatedAt: now.Add(time.Duration(i) * time.Second),
		}))
	}
	tool := NewAlertList(store)
	response, err := tool.Execute(t.Context(), routing.Request{Payload: alertListRequest{}})
	require.NoError(t, err)
	payload := response.Payload.(alertListResponse)
	assert.Len(t, payload.Alerts, defaultAlertLimit)
	assert.True(t, payload.Truncated)
	assert.NotEmpty(t, payload.Coverage)
	response, err = tool.Execute(t.Context(), routing.Request{
		Payload: alertListRequest{Kind: string(alertdomain.AlertKindSyncFailed)},
	})
	require.NoError(t, err)
	payload = response.Payload.(alertListResponse)
	assert.False(t, payload.Truncated)
	require.Len(t, payload.Alerts, 1)
	assert.Equal(t, "0", payload.Alerts[0].ID)
}

func TestAlertListFiltersDefaultsAndRepresentations(t *testing.T) {
	store := alertrepository.NewSQLStore(testutil.OpenSQLite(t))
	now := time.Date(2026, time.October, 11, 12, 0, 0, 0, time.UTC)
	resolvedAt := now.Add(time.Minute)
	alerts := []alertdomain.Alert{
		{ID: "open-stack", Fingerprint: "sync_failed:stack:api", Kind: alertdomain.AlertKindSyncFailed,
			ResourceType: alertdomain.ResourceTypeStack, ResourceID: "api", Status: alertdomain.AlertStatusOpen,
			Title: "Synchronization failed", Message: "apply failed", FailureStage: "apply", ErrorCode: "apply_failed",
			Findings: []alertdomain.Finding{{Code: faults.CodeImageNotFound, Summary: "api:1 is missing", DetectedAt: now}},
			Commit:   "abc", Occurrences: 2, OpenedAt: now, UpdatedAt: now,
			OpenEventID: "event-open", LatestEventID: "event-latest"},
		{ID: "open-node", Fingerprint: "node_disconnected:node:node-1", Kind: alertdomain.AlertKindNodeDisconnected,
			ResourceType: alertdomain.ResourceTypeNode, ResourceID: "node-1", Status: alertdomain.AlertStatusOpen,
			Title: "Node disconnected", Occurrences: 1, OpenedAt: now, UpdatedAt: now.Add(time.Second)},
		{ID: "resolved-stack", Fingerprint: "sync_failed:stack:web", Kind: alertdomain.AlertKindSyncFailed,
			ResourceType: alertdomain.ResourceTypeStack, ResourceID: "web", Status: alertdomain.AlertStatusResolved,
			Title: "Synchronization failed", DeploymentID: "deployment-1", Occurrences: 1, OpenedAt: now,
			UpdatedAt: resolvedAt, ResolvedAt: &resolvedAt,
			Resolution: &alertdomain.AlertResolution{Reason: alertdomain.ResolutionReasonRecovered, Message: "recovered"}},
	}
	for _, alert := range alerts {
		require.NoError(t, store.Create(t.Context(), alert))
	}
	tool := NewAlertList(store)
	properties := tool.Definition().ParametersJSONSchema["properties"].(map[string]any)
	kind := properties["kind"].(map[string]any)
	assert.Contains(t, kind["enum"].([]string), string(alertdomain.AlertKindGitRepositoryUnavailable))

	testCases := []struct {
		name    string
		request alertListRequest
		wantIDs []string
	}{
		{name: "default open", request: alertListRequest{}, wantIDs: []string{"open-node", "open-stack"}},
		{name: "resolved", request: alertListRequest{Status: "resolved"}, wantIDs: []string{"resolved-stack"}},
		{name: "all kind", request: alertListRequest{Status: "all", Kind: string(alertdomain.AlertKindSyncFailed)},
			wantIDs: []string{"resolved-stack", "open-stack"}},
		{name: "resource type", request: alertListRequest{ResourceType: string(alertdomain.ResourceTypeNode)},
			wantIDs: []string{"open-node"}},
		{name: "resource id", request: alertListRequest{ResourceID: "api"}, wantIDs: []string{"open-stack"}},
		{name: "empty", request: alertListRequest{ResourceID: "missing"}, wantIDs: []string{}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			response, err := tool.Execute(t.Context(), routing.Request{Payload: testCase.request})
			require.NoError(t, err)
			payload := response.Payload.(alertListResponse)
			ids := make([]string, 0, len(payload.Alerts))
			for _, alert := range payload.Alerts {
				ids = append(ids, alert.ID)
			}
			assert.Equal(t, testCase.wantIDs, ids)
			if testCase.name == "empty" {
				assert.Empty(t, payload.Alerts)
				assert.Len(t, payload.DiscoveryAlerts, 2)
				assert.NotEmpty(t, payload.DiscoveryScope)
			} else {
				assert.Empty(t, payload.DiscoveryAlerts)
			}
		})
	}

	response, err := tool.Execute(t.Context(), routing.Request{Payload: alertListRequest{Status: "resolved"}})
	require.NoError(t, err)
	encoded, err := json.Marshal(response.Payload)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"alerts": [{
			"id": "resolved-stack",
			"status": "resolved",
			"kind": "sync_failed",
			"resource_type": "stack",
			"resource_id": "web",
			"title": "Synchronization failed",
			"updated_at": "2026-10-11T12:01:00Z",
			"deployment_id": "deployment-1"
		}]
	}`, string(encoded))
	assert.NotContains(t, string(encoded), "message")
	assert.NotContains(t, string(encoded), "fingerprint")
	assert.NotContains(t, string(encoded), "resolution")
	assert.NotContains(t, string(encoded), "occurrences")
	assert.NotContains(t, string(encoded), "event")

	response, err = tool.Execute(t.Context(), routing.Request{Payload: alertListRequest{ResourceID: "api"}})
	require.NoError(t, err)
	encoded, err = json.Marshal(response.Payload)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "deployment_id", "an alert without a deployment must not invent a correlation")
	assert.Contains(t, string(encoded), `"error_code":"apply_failed"`)
	assert.NotContains(t, string(encoded), "findings")

	response, err = NewAlertGet(store).Execute(t.Context(), routing.Request{Payload: alertGetRequest{ID: "open-stack"}})
	require.NoError(t, err)
	encoded, err = json.Marshal(response.Payload)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"alert": {
			"id": "open-stack",
			"fingerprint": "sync_failed:stack:api",
			"kind": "sync_failed",
			"resource_type": "stack",
			"resource_id": "api",
			"status": "open",
			"title": "Synchronization failed",
			"message": "apply failed",
			"findings": [{"code":"image_not_found","summary":"api:1 is missing","detectedAt":"2026-10-11T12:00:00Z"}],
			"failure_stage": "apply",
			"error_code": "apply_failed",
			"commit": "abc",
			"occurrences": 2,
			"opened_at": "2026-10-11T12:00:00Z",
			"updated_at": "2026-10-11T12:00:00Z"
		}
	}`, string(encoded))
	assert.NotContains(t, string(encoded), "event-open")
	assert.NotContains(t, string(encoded), "event-latest")

	response, err = NewAlertGet(store).Execute(t.Context(), routing.Request{Payload: alertGetRequest{ID: "resolved-stack"}})
	require.NoError(t, err)
	encoded, err = json.Marshal(response.Payload)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"deployment_id":"deployment-1"`)
	assert.Contains(t, string(encoded), `"resolved_at":"2026-10-11T12:01:00Z"`)
	assert.Contains(t, string(encoded), `"resolution":{"reason":"recovered","message":"recovered"}`)
}

func TestAlertToolsValidateLimitsAndNotFound(t *testing.T) {
	store := alertrepository.NewSQLStore(testutil.OpenSQLite(t))
	tool := NewAlertList(store)
	for _, limit := range []int{0, maxAlertLimit + 1} {
		t.Run("limit", func(t *testing.T) {
			_, err := tool.Execute(t.Context(), routing.Request{Payload: alertListRequest{Limit: &limit}})
			require.Error(t, err)
		})
	}
	_, err := NewAlertGet(store).Execute(t.Context(), routing.Request{Payload: alertGetRequest{ID: "missing"}})
	require.ErrorIs(t, err, alertdomain.ErrAlertNotFound)
}
