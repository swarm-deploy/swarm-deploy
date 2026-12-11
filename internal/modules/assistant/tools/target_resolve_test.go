package tools

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestTargetResolveAcrossCatalogDeploymentsAndAlerts(t *testing.T) {
	db := testutil.OpenSQLite(t)
	depStore := deploymentstore.NewStore(db)
	alertStore := alertrepository.NewSQLStore(db)
	depSvc := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})

	// Failed deployment for service "api" in stack "testenv-init" that is absent from live catalog.
	initFile := compose.File{Path: "init.yaml", Compose: compose.Compose{Services: compose.Services{
		{Name: "api", Image: "api:v1"},
	}}}
	attempt, err := depSvc.StartIfChanged(t.Context(), "testenv-init", "abc123", initFile, true,
		deploymentcontroller.StartOptions{TargetServices: []string{"api"}})
	require.NoError(t, err)
	require.NotNil(t, attempt)
	require.NoError(t, depSvc.Complete(t.Context(), attempt.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionInitJobFailed,
	}))

	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
		ID: "alert-init", Fingerprint: "fp-init", Kind: alertdomain.AlertKindSyncFailed,
		ResourceType: alertdomain.ResourceTypeStack, ResourceID: "testenv-init",
		Status: alertdomain.AlertStatusOpen, Title: "Init failed", Message: "exit 42",
		DeploymentID: attempt.DeploymentID, Occurrences: 1, OpenedAt: now, UpdatedAt: now,
	}))

	services := NewMockServicesReader(gomock.NewController(t))
	services.EXPECT().ReadAll(gomock.Any()).Return([]servicedomain.Info{
		{Stack: "testenv-valkey", Name: "valkey", FullName: "testenv-valkey_valkey", Managed: true},
		{Stack: "testenv-whoami", Name: "whoami", FullName: "testenv-whoami_whoami", Managed: true},
		{Stack: "testenv-other", Name: "whoami", FullName: "testenv-other_whoami", Managed: false},
	}, nil).AnyTimes()

	tool := NewTargetResolve(services, depStore, alertStore, nil)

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
	})

	t.Run("failed deployment service absent from catalog", func(t *testing.T) {
		res, execErr := tool.Execute(t.Context(), routing.Request{Payload: targetResolveRequest{Query: "api"}})
		require.NoError(t, execErr)
		payload := res.Payload.(targetResolveResponse)
		assert.Equal(t, "unique", payload.Status)
		require.Len(t, payload.Candidates, 1)
		assert.Equal(t, "testenv-init", payload.Candidates[0].Stack)
		assert.False(t, payload.Candidates[0].InCatalog)
		assert.Equal(t, attempt.DeploymentID, payload.Candidates[0].LatestDeploymentID)
		assert.Equal(t, []string{"alert-init"}, payload.Candidates[0].OpenAlertIDs)
		require.Len(t, payload.RelatedAlerts, 1)
	})

	t.Run("not found", func(t *testing.T) {
		res, execErr := tool.Execute(t.Context(), routing.Request{Payload: targetResolveRequest{Query: "never-existed"}})
		require.NoError(t, execErr)
		payload := res.Payload.(targetResolveResponse)
		assert.Equal(t, "not_found", payload.Status)
		assert.Empty(t, payload.Candidates)
	})
}
