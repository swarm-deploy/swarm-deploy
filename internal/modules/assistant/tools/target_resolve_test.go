package tools

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	gitopsmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestTargetResolveAcrossCatalogGitOpsStateAndAlerts(t *testing.T) {
	db := testutil.OpenSQLite(t)
	gitopsStore := modelstore.NewSQLStore(db)
	alertStore := alertrepository.NewSQLStore(db)

	require.NoError(t, gitopsStore.Update(t.Context(), func(runtime *gitopsmodel.Runtime) {
		runtime.Stacks["testenv-init"] = gitopsmodel.Stack{
			LastError: "init_failed",
			Services: map[string]gitopsmodel.Service{
				"api": {
					Image:      "api:v1",
					SyncStatus: gitopsmodel.SyncStatusOutOfSync,
					SyncError:  "init_failed",
				},
			},
		}
		runtime.Stacks["testenv-broken"] = gitopsmodel.Stack{
			LastError: "process_interrupted",
			Services: map[string]gitopsmodel.Service{
				"api": {
					Image:      "alpine:missing",
					SyncStatus: gitopsmodel.SyncStatusOutOfSync,
					SyncError:  "process_interrupted",
				},
			},
		}
	}))

	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
		ID: "alert-init", Fingerprint: "fp-init", Kind: alertdomain.AlertKindSyncFailed,
		ResourceType: alertdomain.ResourceTypeStack, ResourceID: "testenv-init",
		Status: alertdomain.AlertStatusOpen, Title: "Init failed", Message: "exit 42",
		ErrorCode: "init_failed", DeploymentID: "dep-init", Occurrences: 1, OpenedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
		ID: "alert-broken", Fingerprint: "fp-broken", Kind: alertdomain.AlertKindSyncFailed,
		ResourceType: alertdomain.ResourceTypeStack, ResourceID: "testenv-broken",
		Status: alertdomain.AlertStatusOpen, Title: "Sync failed", Message: "missing image",
		ErrorCode: "process_interrupted", DeploymentID: "dep-broken", Occurrences: 15, OpenedAt: now, UpdatedAt: now,
	}))

	services := NewMockServicesReader(gomock.NewController(t))
	services.EXPECT().List(gomock.Any(), servicedomain.ListFilter{}).Return([]servicedomain.Info{
		{Stack: "testenv-valkey", Name: "valkey", FullName: "testenv-valkey_valkey", Managed: true},
		{Stack: "testenv-whoami", Name: "whoami", FullName: "testenv-whoami_whoami", Managed: true},
		{Stack: "testenv-other", Name: "whoami", FullName: "testenv-other_whoami", Managed: false},
		{Stack: "testenv-broken", Name: "api", FullName: "testenv-broken_api", Managed: false},
	}, nil).AnyTimes()

	stacks := func() []config.StackSpec { return []config.StackSpec{{Name: "testenv-unreconciled"}} }
	tool := NewTargetResolve(services, gitopsStore, stacks, alertStore, nil)

	t.Run("unique catalog service", func(t *testing.T) {
		res, execErr := tool.Execute(t.Context(), routing.Request{Payload: targetResolveRequest{Query: "valkey"}})
		require.NoError(t, execErr)
		payload := res.Payload.(targetResolveResponse)
		assert.Equal(t, "unique", payload.Status)
		require.Len(t, payload.Candidates, 1)
		assert.Equal(t, "testenv-valkey", payload.Candidates[0].Stack)
		assert.Equal(t, "valkey", payload.Candidates[0].Service)
		assert.True(t, payload.Candidates[0].InCatalog)
	})

	t.Run("ambiguous duplicate short name", func(t *testing.T) {
		res, execErr := tool.Execute(t.Context(), routing.Request{Payload: targetResolveRequest{Query: "whoami"}})
		require.NoError(t, execErr)
		payload := res.Payload.(targetResolveResponse)
		assert.Equal(t, "ambiguous", payload.Status)
		require.Len(t, payload.Candidates, 2)
		assert.False(t, payload.Candidates[0].Managed && payload.Candidates[1].Managed)
		assert.NotContains(t, payload.Guidance, "related_alerts")
		assert.Contains(t, payload.Guidance, "Ask the user")
	})

	t.Run("includes failed init service absent from catalog alongside live api and correlates both alerts", func(t *testing.T) {
		res, execErr := tool.Execute(t.Context(), routing.Request{Payload: targetResolveRequest{Query: "api"}})
		require.NoError(t, execErr)
		payload := res.Payload.(targetResolveResponse)
		assert.Equal(t, "ambiguous", payload.Status)
		require.Len(t, payload.Candidates, 2)

		var initCand *targetCandidate
		for i := range payload.Candidates {
			if payload.Candidates[i].Stack == "testenv-init" {
				initCand = &payload.Candidates[i]
			}
		}
		require.NotNil(t, initCand)
		assert.False(t, initCand.InCatalog)
		assert.Equal(t, "gitops", initCand.MatchSource)
		assert.Equal(t, gitopsmodel.SyncStatus(gitopsmodel.SyncStatusOutOfSync), initCand.SyncStatus)
		assert.Equal(t, "init_failed", initCand.SyncError)
		assert.Equal(t, []string{"alert-init"}, initCand.OpenAlertIDs)

		alertIDs := make([]string, 0, len(payload.RelatedAlerts))
		for _, a := range payload.RelatedAlerts {
			alertIDs = append(alertIDs, a.ID)
		}
		assert.ElementsMatch(t, []string{"alert-init", "alert-broken"}, alertIDs)
		assert.Contains(t, payload.Guidance, "related_alerts")
		assert.Contains(t, payload.Guidance, "incident_context_get")
	})

	t.Run("configured stack without prior reconciliation", func(t *testing.T) {
		res, execErr := tool.Execute(t.Context(), routing.Request{Payload: targetResolveRequest{Query: "testenv-unreconciled"}})
		require.NoError(t, execErr)
		payload := res.Payload.(targetResolveResponse)
		assert.Equal(t, "unique", payload.Status)
		require.Len(t, payload.Candidates, 1)
		assert.Equal(t, "testenv-unreconciled", payload.Candidates[0].Stack)
		assert.Equal(t, "config", payload.Candidates[0].MatchSource)
	})

	t.Run("not found", func(t *testing.T) {
		res, execErr := tool.Execute(t.Context(), routing.Request{Payload: targetResolveRequest{Query: "never-existed"}})
		require.NoError(t, execErr)
		payload := res.Payload.(targetResolveResponse)
		assert.Equal(t, "not_found", payload.Status)
		assert.Empty(t, payload.Candidates)
	})
}
