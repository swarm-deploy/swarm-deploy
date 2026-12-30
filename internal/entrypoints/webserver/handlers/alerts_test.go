package handlers

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestAlertsAPIReadsPersistedAlerts(t *testing.T) {
	ctx := context.Background()
	store := alertrepository.NewSQLStore(testutil.OpenSQLite(t))
	now := time.Date(2026, 9, 22, 10, 0, 0, 0, time.UTC)
	open := alertdomain.Alert{ID: "open-id", Fingerprint: "open", Status: alertdomain.AlertStatusOpen, Kind: alertdomain.AlertKindSyncFailed, ResourceType: alertdomain.ResourceTypeStack, ResourceID: "api", Title: "Synchronization failed", Message: "image missing", FailureStage: "apply", ErrorCode: "apply_failed", DeploymentID: "deployment", Commit: "sha", Occurrences: 1, OpenedAt: now, UpdatedAt: now, OpenEventID: "event", LatestEventID: "event"}
	open.Findings = []alertdomain.Finding{{
		Code: faults.CodeImageNotFound, Summary: "image api:1 missing", DetectedAt: now,
	}}
	resolvedAt := now.Add(time.Minute)
	resolved := open
	resolved.ID = "resolved-id"
	resolved.Fingerprint = "resolved"
	resolved.Status = alertdomain.AlertStatusResolved
	resolved.ResolvedAt = &resolvedAt
	resolved.Resolution = &alertdomain.AlertResolution{Reason: alertdomain.ResolutionReasonResourceRemoved, Message: "Stack removed from desired configuration", EventID: "configuration"}
	require.NoError(t, store.Create(ctx, open), "persist open alert")
	require.NoError(t, store.Create(ctx, resolved), "persist resolved alert")
	h := &handler{alerts: store}

	response, err := h.ListAlerts(ctx, generated.ListAlertsParams{Status: generated.NewOptAlertStatus(generated.AlertStatusOpen)})
	require.NoError(t, err, "list open alerts")
	require.Len(t, response.Alerts, 1, "status filter")
	assert.Equal(t, "open-id", response.Alerts[0].ID, "persisted alert should be returned")
	assert.Equal(t, "apply", response.Alerts[0].FailureStage.Value)
	assert.Equal(t, "apply_failed", response.Alerts[0].ErrorCode.Value)
	assert.Equal(t, "deployment", response.Alerts[0].DeploymentId.Value)
	wantFindings := []generated.AlertFinding{{
		Code: "image_not_found", Summary: "image api:1 missing", DetectedAt: now,
	}}
	assert.Equal(t, wantFindings, response.Alerts[0].Findings)

	details, err := h.GetAlert(ctx, generated.GetAlertParams{ID: "resolved-id"})
	require.NoError(t, err, "get alert details")
	assert.Equal(t, "resolved-id", details.ID, "requested alert")
	assert.Equal(t, wantFindings, details.Findings)

	encoded, err := details.MarshalJSON()
	require.NoError(t, err)
	assert.Contains(t, string(encoded),
		`"findings":[{"code":"image_not_found","summary":"image api:1 missing","detectedAt":"2026-09-22T10:00:00Z"}]`)
	assert.True(t, details.Resolution.IsSet(), "resolution should be mapped")
	assert.Equal(t, generated.AlertResolutionReasonResourceRemoved, details.Resolution.Value.Reason)
}

func TestAlertFindingCodeContract(t *testing.T) {
	alert := toGeneratedAlert(alertdomain.Alert{
		Kind: alertdomain.AlertKindSyncFailed, ResourceType: alertdomain.ResourceTypeStack,
		Status: alertdomain.AlertStatusOpen, Occurrences: 1,
		Findings: []alertdomain.Finding{{Code: faults.CodeImageExtractionFailed}},
	})
	require.Equal(t, string(faults.CodeImageExtractionFailed), alert.Findings[0].Code)
	require.NoError(t, alert.Validate())
}

func TestMessengerAlertResponseContract(t *testing.T) {
	response := generated.AlertsResponse{Alerts: toGeneratedAlerts([]alertdomain.Alert{
		{Kind: alertdomain.AlertKindSyncFailed, ResourceType: alertdomain.ResourceTypeStack,
			Status: alertdomain.AlertStatusOpen, Occurrences: 1},
		{Kind: alertdomain.AlertKindMessengerUnavailable, ResourceType: alertdomain.ResourceTypeMessenger,
			Status: alertdomain.AlertStatusOpen, Occurrences: 1},
		{Kind: alertdomain.AlertKindMessengerMisconfigured, ResourceType: alertdomain.ResourceTypeMessenger,
			Status: alertdomain.AlertStatusOpen, Occurrences: 1},
	})}
	require.NoError(t, response.Validate())
}

func TestAlertsAPIStackFilter(t *testing.T) {
	ctx := context.Background()
	store := alertrepository.NewSQLStore(testutil.OpenSQLite(t))
	now := time.Date(2026, 10, 16, 10, 0, 0, 0, time.UTC)
	for index, resource := range []struct {
		name string
		kind alertdomain.ResourceType
	}{
		{name: "app", kind: alertdomain.ResourceTypeStack},
		{name: "other", kind: alertdomain.ResourceTypeStack},
		{name: "app", kind: alertdomain.ResourceTypeNode},
	} {
		id := fmt.Sprint(index)
		require.NoError(t, store.Create(ctx, alertdomain.Alert{
			ID: id, Fingerprint: id, Kind: alertdomain.AlertKindSyncFailed,
			ResourceType: resource.kind, ResourceID: resource.name, Status: alertdomain.AlertStatusOpen,
			Title: "Failure", Message: "Unavailable", Occurrences: 1,
			OpenedAt: now, UpdatedAt: now.Add(time.Duration(index) * time.Minute), OpenEventID: id, LatestEventID: id,
		}))
	}
	h := &handler{alerts: store}
	for _, tc := range []struct {
		name   string
		params generated.ListAlertsParams
		ids    []string
	}{
		{"limited", generated.ListAlertsParams{Stack: generated.NewOptString("app"), Status: generated.NewOptAlertStatus("open"), Limit: generated.NewOptInt32(1)}, []string{"0"}},
		{"other", generated.ListAlertsParams{Stack: generated.NewOptString("other"), Status: generated.NewOptAlertStatus("open")}, []string{"1"}},
		{"unknown", generated.ListAlertsParams{Stack: generated.NewOptString("unknown")}, []string{}},
		{"resolved", generated.ListAlertsParams{Stack: generated.NewOptString("app"), Status: generated.NewOptAlertStatus("resolved")}, []string{}},
		{"all open", generated.ListAlertsParams{Status: generated.NewOptAlertStatus("open")}, []string{"2", "1", "0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err := h.ListAlerts(ctx, tc.params)
			require.NoError(t, err)
			ids := make([]string, 0, len(response.Alerts))
			for _, alert := range response.Alerts {
				ids = append(ids, alert.ID)
			}
			assert.Equal(t, tc.ids, ids)
		})
	}
}
