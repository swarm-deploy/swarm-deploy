package tools

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestIncidentContextGetValidationAndExecution(t *testing.T) {
	db := testutil.OpenSQLite(t)
	depStore := deploymentstore.NewStore(db)
	alertStore := alertrepository.NewSQLStore(db)
	depSvc := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})

	file := compose.File{Path: "broken.yaml", Compose: compose.Compose{Services: compose.Services{
		{Name: "api", Image: "broken:missing"},
	}}}
	attempt, err := depSvc.StartIfChanged(t.Context(), "testenv-broken", "c0ffee", file, true,
		deploymentcontroller.StartOptions{TargetServices: []string{"api"}})
	require.NoError(t, err)
	require.NoError(t, depSvc.Complete(t.Context(), attempt.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionConvergenceFailed,
	}))
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
		ID: "alert-1", Fingerprint: "fp-1", Kind: alertdomain.AlertKindSyncFailed,
		ResourceType: alertdomain.ResourceTypeStack, ResourceID: "testenv-broken",
		Status: alertdomain.AlertStatusOpen, Title: "Deploy failed", Message: "image not found",
		DeploymentID: attempt.DeploymentID, Occurrences: 1, OpenedAt: now, UpdatedAt: now,
	}))

	repo := git.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().Show(gomock.Any(), "c0ffee").Return(git.Commit{Time: now, Message: "broken"}, nil).AnyTimes()
	agg := aggregation.NewModule(depStore, alertStore, repo, nil)
	tool := NewIncidentContextGet(agg.IncidentDossier)

	_, err = tool.Execute(t.Context(), routing.Request{Payload: incidentContextGetRequest{}})
	require.ErrorContains(t, err, "at least one")

	res, err := tool.Execute(t.Context(), routing.Request{
		Payload: incidentContextGetRequest{AlertID: "alert-1"},
	})
	require.NoError(t, err)
	dossier := res.Payload.(incidentdossier.Dossier)
	assert.Equal(t, []string{"alert-1"}, dossier.AlertIDs)
	assert.Equal(t, []string{attempt.DeploymentID}, dossier.DeploymentIDs)
	assert.Equal(t, []incidentdossier.Resource{{Stack: "testenv-broken", Service: "api"}}, dossier.Resources)
	assert.Len(t, dossier.Timelines, 1)

	t.Run("service without stack returns single matching open service alert", func(t *testing.T) {
		require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
			ID: "alert-only-svc", Fingerprint: "fp-only-svc", Kind: alertdomain.AlertKindSyncFailed,
			ResourceType: alertdomain.ResourceTypeService, ResourceID: "solo/payments",
			Status: alertdomain.AlertStatusOpen, Title: "Payments failed", Message: "crash",
			Occurrences: 1, OpenedAt: now, UpdatedAt: now,
		}))

		svcRes, svcErr := tool.Execute(t.Context(), routing.Request{
			Payload: incidentContextGetRequest{Service: "payments"},
		})
		require.NoError(t, svcErr)
		svcDossier := svcRes.Payload.(incidentdossier.Dossier)
		assert.Equal(t, []string{"alert-only-svc"}, svcDossier.AlertIDs)
		assert.Equal(t, []incidentdossier.Resource{{Stack: "solo", Service: "payments"}}, svcDossier.Resources)
	})

	t.Run("service without stack returns ambiguous target error across multiple stacks", func(t *testing.T) {
		require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
			ID: "alert-amb-1", Fingerprint: "fp-amb-1", Kind: alertdomain.AlertKindSyncFailed,
			ResourceType: alertdomain.ResourceTypeService, ResourceID: "stack-a/shared",
			Status: alertdomain.AlertStatusOpen, Title: "A failed", Message: "err",
			Occurrences: 1, OpenedAt: now, UpdatedAt: now,
		}))
		require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
			ID: "alert-amb-2", Fingerprint: "fp-amb-2", Kind: alertdomain.AlertKindSyncFailed,
			ResourceType: alertdomain.ResourceTypeService, ResourceID: "stack-b/shared",
			Status: alertdomain.AlertStatusOpen, Title: "B failed", Message: "err",
			Occurrences: 1, OpenedAt: now, UpdatedAt: now,
		}))

		_, ambErr := tool.Execute(t.Context(), routing.Request{
			Payload: incidentContextGetRequest{Service: "shared"},
		})
		var targetErr *AmbiguousServiceTargetError
		require.ErrorAs(t, ambErr, &targetErr)
		assert.Equal(t, []string{"stack-a/shared", "stack-b/shared"}, targetErr.Candidates)
	})
}
