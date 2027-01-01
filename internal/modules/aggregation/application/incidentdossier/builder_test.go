package incidentdossier_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestBuilderCorrelatesAlertDeploymentAndResources(t *testing.T) {
	db := testutil.OpenSQLite(t)
	depStore := deploymentstore.NewStore(db)
	alertStore := alertrepository.NewSQLStore(db)
	depSvc := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})

	file := compose.File{Path: "init.yaml", Compose: compose.Compose{Services: compose.Services{
		{Name: "api", Image: "api:v1"},
	}}}
	attempt, err := depSvc.StartIfChanged(t.Context(), "testenv-init", "deadbeef", file, true,
		deploymentcontroller.StartOptions{TargetServices: []string{"api"}})
	require.NoError(t, err)
	require.NotNil(t, attempt)
	require.NoError(t, depSvc.Complete(t.Context(), attempt.ID, deploymentcontroller.Completion{
		Outcome:    deploymentcontroller.CompletionInitJobFailed,
		Diagnostic: errors.New("init job migrate exited with code 42: MIGRATION_SCHEMA_VERSION_MISMATCH"),
	}))

	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
		ID: "alert-linked", Fingerprint: "fp-1", Kind: alertdomain.AlertKindSyncFailed,
		ResourceType: alertdomain.ResourceTypeStack, ResourceID: "testenv-init",
		Status: alertdomain.AlertStatusOpen, Title: "Init job failed",
		Message: "init job migrate exited 42", DeploymentID: attempt.DeploymentID,
		ErrorCode: "init_job_failed", Occurrences: 1, OpenedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
		ID: "alert-unrelated", Fingerprint: "fp-2", Kind: alertdomain.AlertKindSyncFailed,
		ResourceType: alertdomain.ResourceTypeStack, ResourceID: "testenv-init",
		Status: alertdomain.AlertStatusOpen, Title: "Older failure",
		Message: "unrelated", DeploymentID: "other-deployment",
		Occurrences: 1, OpenedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour),
	}))

	repo := git.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().Show(gomock.Any(), "deadbeef").Return(git.Commit{
		Time: now.Add(-time.Minute), Author: "Dev", Message: "Run schema migration",
	}, nil).AnyTimes()
	mod := aggregation.NewModule(depStore, alertStore, repo, nil)
	builder := mod.IncidentDossier

	t.Run("by alert id follows deployment and extracts service resource", func(t *testing.T) {
		dossier, buildErr := builder.Build(t.Context(), incidentdossier.Request{
			AlertIDs:        []string{"alert-linked", "missing-alert"},
			IncludeTimeline: true,
		})
		require.NoError(t, buildErr)
		assert.Equal(t, []string{"alert-linked"}, dossier.AlertIDs)
		assert.Equal(t, []string{attempt.DeploymentID}, dossier.DeploymentIDs)
		assert.Equal(t, []incidentdossier.Resource{{Stack: "testenv-init", Service: "api"}}, dossier.Resources)
		assert.Equal(t, []string{"missing-alert"}, dossier.Completeness.MissingAlertIDs)
		require.Len(t, dossier.Deployments, 1)
		assert.Contains(t, dossier.Deployments[0].ErrorDiagnostic, "MIGRATION_SCHEMA_VERSION_MISMATCH")
		require.Len(t, dossier.Timelines, 1)
		assert.Equal(t, attempt.DeploymentID, dossier.Timelines[0].DeploymentID)
	})

	t.Run("by deployment id correlates only matching alert", func(t *testing.T) {
		dossier, buildErr := builder.Build(t.Context(), incidentdossier.Request{
			DeploymentIDs: []string{attempt.DeploymentID},
		})
		require.NoError(t, buildErr)
		assert.Equal(t, []string{"alert-linked"}, dossier.AlertIDs)
		assert.Equal(t, []string{attempt.DeploymentID}, dossier.DeploymentIDs)
	})

	t.Run("by stack and service discovers failed deployment and open alert", func(t *testing.T) {
		dossier, buildErr := builder.Build(t.Context(), incidentdossier.Request{
			Stack:   "testenv-init",
			Service: "api",
		})
		require.NoError(t, buildErr)
		assert.Contains(t, dossier.AlertIDs, "alert-linked")
		assert.Contains(t, dossier.DeploymentIDs, attempt.DeploymentID)
		assert.Equal(t, []incidentdossier.Resource{{Stack: "testenv-init", Service: "api"}}, dossier.Resources)
	})
}

func TestBuilderServiceScopeExcludesNeighborServiceDeploymentsAndSupportsPreTargetFailure(t *testing.T) {
	db := testutil.OpenSQLite(t)
	depStore := deploymentstore.NewStore(db)
	alertStore := alertrepository.NewSQLStore(db)
	depSvc := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})

	// Stack "prod" contains both "api" and "worker".
	// First deploy touches "api", then three subsequent deploys touch only "worker".
	apiFile := compose.File{Path: "prod.yaml", Compose: compose.Compose{Services: compose.Services{
		{Name: "api", Image: "api:v1"},
		{Name: "worker", Image: "worker:v1"},
	}}}
	apiAttempt, err := depSvc.StartIfChanged(t.Context(), "prod", "c001", apiFile, true,
		deploymentcontroller.StartOptions{TargetServices: []string{"api"}})
	require.NoError(t, err)
	require.NotNil(t, apiAttempt)
	require.NoError(t, depSvc.Complete(t.Context(), apiAttempt.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionSucceeded,
	}))

	workerDeployIDs := make([]string, 0, 3)
	for i, tag := range []string{"v2", "v3", "v4"} {
		workerFile := compose.File{Path: "prod.yaml", Compose: compose.Compose{Services: compose.Services{
			{Name: "api", Image: "api:v1"},
			{Name: "worker", Image: "worker:" + tag},
		}}}
		workerAttempt, startErr := depSvc.StartIfChanged(t.Context(), "prod", "c00"+string(rune('2'+i)), workerFile, true,
			deploymentcontroller.StartOptions{TargetServices: []string{"worker"}})
		require.NoError(t, startErr)
		require.NotNil(t, workerAttempt)
		require.NoError(t, depSvc.Complete(t.Context(), workerAttempt.ID, deploymentcontroller.Completion{
			Outcome: deploymentcontroller.CompletionSucceeded,
		}))
		workerDeployIDs = append(workerDeployIDs, workerAttempt.DeploymentID)
	}

	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	repo := git.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().Show(gomock.Any(), gomock.Any()).Return(git.Commit{
		Time: now.Add(-time.Minute), Author: "Dev", Message: "Deploy",
	}, nil).AnyTimes()
	builder := aggregation.NewModule(depStore, alertStore, repo, nil).IncidentDossier

	t.Run("prod/api selects only api deployment and never pulls worker", func(t *testing.T) {
		dossier, buildErr := builder.Build(t.Context(), incidentdossier.Request{
			Stack:           "prod",
			Service:         "api",
			IncludeTimeline: true,
		})
		require.NoError(t, buildErr)
		assert.Equal(t, []string{apiAttempt.DeploymentID}, dossier.DeploymentIDs)
		for _, workerDepID := range workerDeployIDs {
			assert.NotContains(t, dossier.DeploymentIDs, workerDepID)
		}
		assert.Equal(t, []incidentdossier.Resource{{Stack: "prod", Service: "api"}}, dossier.Resources)
		require.Len(t, dossier.Timelines, 1)
		assert.Equal(t, apiAttempt.DeploymentID, dossier.Timelines[0].DeploymentID)
	})

	t.Run("pre-target failure with direct alert link is included for service", func(t *testing.T) {
		preTargetFile := compose.File{Path: "pre.yaml", Compose: compose.Compose{Services: compose.Services{
			{Name: "api", Image: "api:v2"},
			{Name: "worker", Image: "worker:v1"},
		}}}
		preAttempt, startErr := depSvc.StartIfChanged(t.Context(), "prestack", "dead00", preTargetFile, true,
			deploymentcontroller.StartOptions{TargetServices: []string{}})
		require.NoError(t, startErr)
		require.NotNil(t, preAttempt)
		require.NoError(t, depSvc.Complete(t.Context(), preAttempt.ID, deploymentcontroller.Completion{
			Outcome:    deploymentcontroller.CompletionApplyFailed,
			Diagnostic: errors.New("failed before targeting services"),
		}))
		require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
			ID: "alert-pretarget", Fingerprint: "fp-pre", Kind: alertdomain.AlertKindSyncFailed,
			ResourceType: alertdomain.ResourceTypeStack, ResourceID: "prestack",
			Status: alertdomain.AlertStatusOpen, Title: "Pre-target failure",
			Message: "failed before start", DeploymentID: preAttempt.DeploymentID,
			Occurrences: 1, OpenedAt: now, UpdatedAt: now,
		}))

		dossier, buildErr := builder.Build(t.Context(), incidentdossier.Request{
			Stack:           "prestack",
			Service:         "api",
			IncludeTimeline: true,
		})
		require.NoError(t, buildErr)
		assert.Equal(t, []string{"alert-pretarget"}, dossier.AlertIDs)
		assert.Equal(t, []string{preAttempt.DeploymentID}, dossier.DeploymentIDs)
		assert.Equal(t, []incidentdossier.Resource{{Stack: "prestack", Service: "api"}}, dossier.Resources)
		require.Len(t, dossier.Timelines, 1)
		assert.Equal(t, preAttempt.DeploymentID, dossier.Timelines[0].DeploymentID)
	})

	t.Run("service without stack finds open service alert when no deployments exist", func(t *testing.T) {
		require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
			ID: "alert-orphan-svc", Fingerprint: "fp-orphan", Kind: alertdomain.AlertKindSyncFailed,
			ResourceType: alertdomain.ResourceTypeService, ResourceID: "solo-stack/payments",
			Status: alertdomain.AlertStatusOpen, Title: "Payments alert",
			Message: "failing health", Occurrences: 1, OpenedAt: now, UpdatedAt: now,
		}))

		// A global limit before service matching used to hide this incident.
		for i := range 50 {
			id := fmt.Sprintf("other-%d", i)
			require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
				ID: id, Fingerprint: id, Kind: alertdomain.AlertKindSyncFailed,
				ResourceType: alertdomain.ResourceTypeService, ResourceID: "other/" + id,
				Status: alertdomain.AlertStatusOpen, OpenedAt: now, UpdatedAt: now.Add(time.Minute),
			}))
		}

		dossier, buildErr := builder.Build(t.Context(), incidentdossier.Request{
			Service: "payments",
		})
		require.NoError(t, buildErr)
		assert.Equal(t, incidentdossier.SourceStatusOK, dossier.Completeness.AlertsStatus)
		assert.Equal(t, incidentdossier.SourceStatusOK, dossier.Completeness.DeploymentsStatus)
		assert.Equal(t, []string{"alert-orphan-svc"}, dossier.AlertIDs)
		assert.Empty(t, dossier.DeploymentIDs)
		assert.Equal(t, []incidentdossier.Resource{{Stack: "solo-stack", Service: "payments"}}, dossier.Resources)
	})
}
