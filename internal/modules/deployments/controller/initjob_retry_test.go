package controller

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/initjob"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestInitJobCreationFailureRetryEligibilityPersistsAcrossRestart(t *testing.T) {
	for _, tc := range []struct {
		name      string
		retryable bool
	}{
		{"unavailable", true},
		{"invalid", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DOCKER_AUTH_CONFIG", "")
			t.Setenv("DOCKER_CONFIG", t.TempDir())
			cause := errors.New("Docker API failure")
			if tc.retryable {
				cause = swarm.NewDockerUnavailableError(cause)
			}
			manager := swarm.NewMockServiceManager(gomock.NewController(t))
			manager.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).Return("", cause)
			runner := initjob.NewInitJobRunner(&swarm.Swarm{Services: manager}, time.Millisecond, time.Second, &metrics.NopDeploys{})
			_, creationErr := runner.Run(t.Context(), initjob.Spec{StackName: "app", ServiceName: "api",
				Job: compose.InitJob{Name: "migrate", Image: "busybox:1.36"}})
			require.Error(t, creationErr)
			assert.ErrorContains(t, creationErr, "create init job service app_migrate-")
			if tc.retryable {
				var unavailable *swarm.DockerUnavailableError
				require.ErrorAs(t, creationErr, &unavailable)
				var temporary faults.Error
				require.ErrorAs(t, creationErr, &temporary)
				assert.True(t, temporary.Temporary())
			}

			now := time.Now().UTC()
			clock := func() time.Time { return now }
			db, lifecycle, bus := openService(t, WithClock(clock))
			desired := desiredServices("api")
			first, err := lifecycle.StartIfChanged(t.Context(), "app", "first", desired, true, StartOptions{TargetServices: desired.Compose.Services.Names()})
			require.NoError(t, err)
			require.NotNil(t, first)
			require.NoError(t, lifecycle.Complete(t.Context(), first.ID, Completion{
				Outcome: CompletionInitJobFailed, Diagnostic: creationErr,
			}))
			stored, err := deploymentstore.NewStore(db).Get(t.Context(), first.DeploymentID)
			require.NoError(t, err)
			assert.Equal(t, "init_failed", stored.ErrorCode)
			assert.Equal(t, tc.retryable, stored.Retryable)
			require.Len(t, stored.Attempts, 1)
			assert.Equal(t, tc.retryable, stored.Attempts[0].Retryable)

			// Recreate the lifecycle using only SQLite retry metadata.
			lifecycle = NewService(db, bus, WithClock(clock))
			now = now.Add(automaticRetryDelay - time.Nanosecond)
			next, err := lifecycle.StartIfChanged(t.Context(), "app", "tick", desired, false, StartOptions{TargetServices: desired.Compose.Services.Names()})
			require.NoError(t, err)
			assert.Nil(t, next)
			now = now.Add(time.Nanosecond)
			next, err = lifecycle.StartIfChanged(t.Context(), "app", "tick", desired, false, StartOptions{TargetServices: desired.Compose.Services.Names()})
			require.NoError(t, err)
			if tc.retryable {
				require.NotNil(t, next)
				assert.Equal(t, first.DeploymentID, next.DeploymentID)
				assert.Equal(t, 2, next.Number)
			} else {
				assert.Nil(t, next)
				manual, manualErr := lifecycle.StartIfChanged(t.Context(), "app", "manual", desired, false,
					StartOptions{ManualRetry: true, TargetServices: desired.Compose.Services.Names()})
				require.NoError(t, manualErr)
				require.NotNil(t, manual)
				assert.Equal(t, 2, manual.Number)
			}
		})
	}
}
