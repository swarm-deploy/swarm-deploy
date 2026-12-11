package aggregation

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestModuleUsesExistingStoreAndGitShowWithJournalDisabled(t *testing.T) {
	db := testutil.OpenSQLite(t)
	service := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})
	file := compose.File{Path: "stack.yaml", Compose: compose.Compose{Services: compose.Services{{Name: "api", Image: "api:v2"}}}}
	attempt, err := service.StartIfChanged(t.Context(), "prod", "abc123", file, true,
		deploymentcontroller.StartOptions{TargetServices: []string{"api"}})
	require.NoError(t, err)
	require.NotNil(t, attempt)
	require.NoError(t, service.Complete(t.Context(), attempt.ID,
		deploymentcontroller.Completion{Outcome: deploymentcontroller.CompletionSucceeded}))
	repository := git.NewMockRepository(gomock.NewController(t))
	repository.EXPECT().Show(gomock.Any(), "abc123").Return(git.Commit{Time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Author: "Artem", Message: "Update api image", Files: []git.CommitFileDiff{{Patch: "DO_NOT_EXPOSE_DIFF"}}}, nil).Times(1)
	module := NewModule(deploymentstore.NewStore(db), alertrepository.NewSQLStore(db), repository, nil)
	result, err := module.DeploymentTimeline.Build(t.Context(), attempt.DeploymentID)
	require.NoError(t, err)
	assert.Equal(t, attempt.DeploymentID, result.Deployment.ID)
	assert.Equal(t, 1, result.Deployment.AttemptCount)
	assert.Equal(t, deploymenttimeline.CommitCreated, result.Events[0].Kind)
	assert.Equal(t, "Update api image", result.Events[0].Commit.Message)
	assert.Equal(t, deploymenttimeline.AttemptSucceeded, result.Events[len(result.Events)-1].Kind)
	assert.False(t, result.Completeness.JournalAvailable)
}
