package controller

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

func TestCompletePersistsLifecycleBaselineAndEvents(t *testing.T) {
	observedAt := time.Date(2026, time.October, 30, 12, 0, 0, 0, time.UTC)
	const maskedRegistryDiagnostic = `error from registry: unexpected response {"token":"****"}`
	registryTask := swarm.ServiceTask{
		CurrentState: swarm.TaskStateRejected,
		Error:        `error from registry: unexpected response {"token":"private-value"}`,
		Spec:         swarm.NewTaskSpec(dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Image: "api:2"}}),
	}
	tests := []struct {
		name             string
		completion       Completion
		wantStatus       deploymentmodel.Status
		wantPhase        deploymentmodel.Phase
		wantApply        deploymentmodel.StageStatus
		wantVerification deploymentmodel.StageStatus
		wantCleanup      deploymentmodel.StageStatus
		wantActual       deploymentmodel.ActualStateStatus
		wantEvent        events.TypeName
		wantEventStage   string
		wantFault        faults.Code
	}{
		{
			name: "success without verification", completion: Completion{Outcome: CompletionSucceeded},
			wantStatus: deploymentmodel.Succeeded, wantPhase: deploymentmodel.PhaseCompleted,
			wantApply: deploymentmodel.StageSucceeded, wantVerification: deploymentmodel.StageSkipped,
			wantCleanup: deploymentmodel.StageSucceeded, wantActual: deploymentmodel.ActualStateUnknown,
			wantEvent: events.TypeNameDeploySuccess,
		},
		{
			name:       "success after verification without observation",
			completion: Completion{Outcome: CompletionSucceeded, VerificationPerformed: true},
			wantStatus: deploymentmodel.Succeeded, wantPhase: deploymentmodel.PhaseCompleted,
			wantApply: deploymentmodel.StageSucceeded, wantVerification: deploymentmodel.StageSucceeded,
			wantCleanup: deploymentmodel.StageSucceeded, wantActual: deploymentmodel.ActualStateUnknown,
			wantEvent: events.TypeNameDeploySuccess,
		},
		{
			name: "success after verification with observation",
			completion: Completion{
				Outcome: CompletionSucceeded, ObservedAt: &observedAt, VerificationPerformed: true,
			},
			wantStatus: deploymentmodel.Succeeded, wantPhase: deploymentmodel.PhaseCompleted,
			wantApply: deploymentmodel.StageSucceeded, wantVerification: deploymentmodel.StageSucceeded,
			wantCleanup: deploymentmodel.StageSucceeded, wantActual: deploymentmodel.ActualStateObserved,
			wantEvent: events.TypeNameDeploySuccess,
		},
		{
			name: "apply failure",
			completion: Completion{Outcome: CompletionApplyFailed,
				Diagnostic: errors.New("docker failed: image not found token=private-value")},
			wantStatus: deploymentmodel.Failed, wantPhase: deploymentmodel.PhaseApply,
			wantApply: deploymentmodel.StageFailed, wantVerification: deploymentmodel.StageSkipped,
			wantCleanup: deploymentmodel.StageSkipped, wantActual: deploymentmodel.ActualStateUnknown,
			wantEvent: events.TypeNameDeployFailed, wantEventStage: "apply",
		},
		{
			name: "wrapped missing image",
			completion: Completion{Outcome: CompletionConvergenceFailed,
				Diagnostic: fmt.Errorf("image api:1 token=private-value: %w", swarm.ErrImageNotFound)},
			wantStatus: deploymentmodel.Failed, wantPhase: deploymentmodel.PhaseVerification,
			wantApply: deploymentmodel.StageSucceeded, wantVerification: deploymentmodel.StageFailed,
			wantCleanup: deploymentmodel.StageSkipped, wantActual: deploymentmodel.ActualStateUnknown,
			wantEvent: events.TypeNameDeployFailed, wantEventStage: "verification", wantFault: faults.CodeImageNotFound,
		},
		{
			name:       "init job failure",
			completion: Completion{Outcome: CompletionInitJobFailed},
			wantStatus: deploymentmodel.Failed, wantPhase: deploymentmodel.PhaseApply,
			wantApply: deploymentmodel.StageFailed, wantVerification: deploymentmodel.StageSkipped,
			wantCleanup: deploymentmodel.StageSkipped, wantActual: deploymentmodel.ActualStateUnknown,
			wantEvent: events.TypeNameDeployFailed, wantEventStage: "apply",
		},
		{
			name: "known convergence failure",
			completion: Completion{Outcome: CompletionConvergenceFailed,
				Diagnostic: errors.New("service api paused: failed-task exit_code=1 token=private-value")},
			wantStatus: deploymentmodel.Failed, wantPhase: deploymentmodel.PhaseVerification,
			wantApply: deploymentmodel.StageSucceeded, wantVerification: deploymentmodel.StageFailed,
			wantCleanup: deploymentmodel.StageSkipped, wantActual: deploymentmodel.ActualStateUnknown,
			wantEvent: events.TypeNameDeployFailed, wantEventStage: "verification",
		},
		{
			name:       "terminal convergence failure with a temporary registry cause",
			completion: Completion{Outcome: CompletionConvergenceFailed, Diagnostic: registryTask.Fault()},
			wantStatus: deploymentmodel.Failed, wantPhase: deploymentmodel.PhaseVerification,
			wantApply: deploymentmodel.StageSucceeded, wantVerification: deploymentmodel.StageFailed,
			wantCleanup: deploymentmodel.StageSkipped, wantActual: deploymentmodel.ActualStateUnknown,
			wantEvent: events.TypeNameDeployFailed, wantEventStage: "verification", wantFault: faults.CodeImagePullFailed,
		},
		{
			name: "verification timeout with a temporary registry cause",
			completion: Completion{Outcome: CompletionVerificationInterrupted,
				Diagnostic: errors.Join(context.DeadlineExceeded, registryTask.Fault())},
			wantStatus: deploymentmodel.Interrupted, wantPhase: deploymentmodel.PhaseVerification,
			wantApply: deploymentmodel.StageSucceeded, wantVerification: deploymentmodel.StageUnknown,
			wantCleanup: deploymentmodel.StageSkipped, wantActual: deploymentmodel.ActualStateUnknown,
			wantEvent: events.TypeNameDeployInterrupted, wantEventStage: "verification", wantFault: faults.CodeImagePullFailed,
		},
		{
			name: "verification interruption",
			completion: Completion{Outcome: CompletionVerificationInterrupted,
				Diagnostic: errors.New("inspect failed: password=private-value")},
			wantStatus: deploymentmodel.Interrupted, wantPhase: deploymentmodel.PhaseVerification,
			wantApply: deploymentmodel.StageSucceeded, wantVerification: deploymentmodel.StageUnknown,
			wantCleanup: deploymentmodel.StageSkipped, wantActual: deploymentmodel.ActualStateUnknown,
			wantEvent: events.TypeNameDeployInterrupted, wantEventStage: "verification",
		},
		{
			name: "cleanup failure without verification",
			completion: Completion{Outcome: CompletionCleanupFailed,
				Diagnostic: errors.New("prune failed: token=private-value"), ObservedAt: &observedAt},
			wantStatus: deploymentmodel.Failed, wantPhase: deploymentmodel.PhaseCleanup,
			wantApply: deploymentmodel.StageSucceeded, wantVerification: deploymentmodel.StageSkipped,
			wantCleanup: deploymentmodel.StageFailed, wantActual: deploymentmodel.ActualStateObserved,
			wantEvent: events.TypeNameDeployFailed, wantEventStage: "cleanup",
		},
		{
			name: "cleanup failure after verification",
			completion: Completion{Outcome: CompletionCleanupFailed,
				Diagnostic: errors.New("prune failed: token=private-value"), ObservedAt: &observedAt,
				VerificationPerformed: true},
			wantStatus: deploymentmodel.Failed, wantPhase: deploymentmodel.PhaseCleanup,
			wantApply: deploymentmodel.StageSucceeded, wantVerification: deploymentmodel.StageSucceeded,
			wantCleanup: deploymentmodel.StageFailed, wantActual: deploymentmodel.ActualStateObserved,
			wantEvent: events.TypeNameDeployFailed, wantEventStage: "cleanup",
		},
		{
			name:       "process interruption",
			completion: Completion{Outcome: CompletionProcessInterrupted},
			wantStatus: deploymentmodel.Interrupted, wantPhase: deploymentmodel.PhaseApply,
			wantApply: deploymentmodel.StageUnknown, wantVerification: deploymentmodel.StageSkipped,
			wantCleanup: deploymentmodel.StageSkipped, wantActual: deploymentmodel.ActualStateUnknown,
			wantEvent: events.TypeNameDeployInterrupted,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			clock := time.Date(2026, time.October, 30, 10, 0, 0, 0, time.UTC)
			db, service, bus := openService(t, WithClock(func() time.Time {
				clock = clock.Add(time.Second)
				return clock
			}))
			subscribe(t, db, bus, testCase.wantEvent)
			attempt, err := service.StartIfChanged(
				t.Context(), "app", "commit", desiredServices("api"), true,
				StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()},
			)
			require.NoError(t, err)
			require.NoError(t, service.Complete(t.Context(), attempt.ID, testCase.completion))

			stored, err := deploymentstore.NewStore(db).Get(t.Context(), attempt.DeploymentID)
			require.NoError(t, err)
			assert.Equal(t, testCase.wantStatus, stored.Status)
			assert.Equal(t, testCase.wantPhase, stored.Phase)
			assert.Equal(t, testCase.wantApply, stored.ApplyStatus)
			assert.Equal(t, testCase.wantVerification, stored.VerificationStatus)
			assert.Equal(t, testCase.wantCleanup, stored.CleanupStatus)
			assert.Equal(t, testCase.wantActual, stored.ActualStateStatus)
			assert.Equal(t, testCase.completion.ObservedAt, stored.ObservedAt)
			require.NotNil(t, stored.FinishedAt)
			assert.False(t, stored.FinishedAt.Before(stored.StartedAt))
			require.Len(t, stored.Attempts, 1)
			assert.Equal(t, stored.Status, stored.Attempts[0].Status)
			assert.Equal(t, stored.Phase, stored.Attempts[0].Phase)
			assert.NotContains(t, stored.ErrorDiagnostic, "private-value")
			if testCase.wantFault == faults.CodeImagePullFailed {
				assert.Contains(t, stored.ErrorDiagnostic, maskedRegistryDiagnostic)
				assert.Equal(t, stored.ErrorCode, stored.Attempts[0].ErrorCode)
				if testCase.completion.Outcome == CompletionConvergenceFailed {
					assert.Equal(t, events.DeployErrorCodeConvergenceFailed, stored.ErrorCode)
					assert.False(t, stored.Retryable)
					assert.False(t, stored.Attempts[0].Retryable)
				} else {
					assert.Equal(t, events.DeployInterruptReasonVerificationUnknown, stored.ErrorCode)
				}
			}

			assertCompletionPublication(
				t, db, testCase.wantEvent, attempt, testCase.completion,
				testCase.wantEventStage, testCase.wantFault,
			)
			baseline, baselineErr := deploymentstore.NewStore(db).BaselineDeploymentID(t.Context(), "app")
			if testCase.wantStatus == deploymentmodel.Succeeded {
				require.NoError(t, baselineErr)
				assert.Equal(t, attempt.DeploymentID, baseline)
			} else {
				assert.ErrorIs(t, baselineErr, deploymentstore.ErrNotFound)
			}
		})
	}
}

func assertCompletionPublication(
	t *testing.T,
	db storage.Database,
	wantType events.TypeName,
	attempt *deploymentmodel.Attempt,
	completion Completion,
	wantStage string,
	wantFault faults.Code,
) {
	t.Helper()
	items := publications(t, db, wantType)
	require.Len(t, items, 1)
	event := items[0].Envelope.Event
	var eventDiagnostic error
	switch wantType {
	case events.TypeNameDeploySuccess:
		actual, ok := event.(*events.DeploySuccess)
		require.True(t, ok)
		assert.Equal(t, attempt.DeploymentID, actual.DeploymentID)
		assert.Equal(t, attempt.ID, actual.AttemptID)
		assert.Equal(t, "app", actual.StackName)
		assert.Equal(t, "commit", actual.Commit)
		require.Len(t, actual.Services, 1)
	case events.TypeNameDeployFailed:
		actual, ok := event.(*events.DeployFailed)
		require.True(t, ok)
		assert.Equal(t, attempt.DeploymentID, actual.DeploymentID)
		assert.Equal(t, attempt.ID, actual.AttemptID)
		assert.Equal(t, "app", actual.StackName)
		assert.Equal(t, "commit", actual.Commit)
		require.Len(t, actual.Services, 1)
		assert.Equal(t, completion.ErrorCode(), actual.ErrorCode)
		assert.Equal(t, wantStage, actual.Stage)
		eventDiagnostic = actual.Error
	case events.TypeNameDeployInterrupted:
		actual, ok := event.(*events.DeployInterrupted)
		require.True(t, ok)
		assert.Equal(t, attempt.DeploymentID, actual.DeploymentID)
		assert.Equal(t, attempt.ID, actual.AttemptID)
		assert.Equal(t, "app", actual.StackName)
		assert.Equal(t, "commit", actual.Commit)
		require.Len(t, actual.Services, 1)
		assert.Equal(t, completion.ErrorCode(), actual.Reason)
		assert.Equal(t, wantStage, actual.Stage)
		eventDiagnostic = actual.Error
	default:
		t.Fatalf("unsupported event type %q", wantType)
	}

	if eventDiagnostic != nil {
		assert.NotContains(t, eventDiagnostic.Error(), "private-value")
	}
	var coded faults.Coded
	if wantFault == "" {
		assert.NotErrorAs(t, eventDiagnostic, &coded)
		return
	}
	require.ErrorAs(t, eventDiagnostic, &coded)
	assert.Equal(t, wantFault, coded.FaultCode())
	if wantFault == faults.CodeImagePullFailed {
		assert.Equal(t, []faults.Cause{
			{Code: wantFault, Summary: "Docker could not pull the image.", Temporary: true},
		}, faults.Causes(eventDiagnostic))
	}

}

func TestFailedCompletionDoesNotReplaceSuccessfulBaseline(t *testing.T) {
	db, service, _ := openService(t)
	first, err := service.StartIfChanged(t.Context(), "app", "first", desiredServices("api"), true, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()})
	require.NoError(t, err)
	require.NoError(t, service.Complete(t.Context(), first.ID, Completion{Outcome: CompletionSucceeded}))
	second, err := service.StartIfChanged(t.Context(), "app", "second", desiredServices("worker"), true, StartOptions{TargetServices: desiredServices("worker").Compose.Services.Names()})
	require.NoError(t, err)
	require.NoError(t, service.Complete(t.Context(), second.ID, Completion{Outcome: CompletionApplyFailed}))

	baseline, err := deploymentstore.NewStore(db).BaselineDeploymentID(t.Context(), "app")
	require.NoError(t, err)
	assert.Equal(t, first.DeploymentID, baseline)
}

func TestCompleteRejectsInvalidOrTerminalTransitions(t *testing.T) {
	tests := []struct {
		name       string
		completion Completion
	}{
		{name: "running outcome", completion: Completion{}},
		{name: "success with error", completion: Completion{Outcome: CompletionSucceeded, Diagnostic: errors.New("failed")}},
		{name: "unsupported outcome", completion: Completion{Outcome: CompletionOutcome("unknown")}},
		{name: "cleanup without observation", completion: Completion{Outcome: CompletionCleanupFailed}},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			db, service, _ := openService(t)
			attempt, err := service.StartIfChanged(t.Context(), "app", "commit", desiredServices("api"), true, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()})
			require.NoError(t, err)
			require.Error(t, service.Complete(t.Context(), attempt.ID, testCase.completion))
			stored, err := deploymentstore.NewStore(db).Get(t.Context(), attempt.DeploymentID)
			require.NoError(t, err)
			assert.Equal(t, deploymentmodel.Running, stored.Status)
			assert.Empty(t, publications(t, db, events.TypeNameDeploySuccess))
			assert.Empty(t, publications(t, db, events.TypeNameDeployFailed))
			assert.Empty(t, publications(t, db, events.TypeNameDeployInterrupted))
		})
	}

	_, service, _ := openService(t)
	first, err := service.StartIfChanged(t.Context(), "app", "first", desiredServices("api"), true, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()})
	require.NoError(t, err)
	require.NoError(t, service.Complete(t.Context(), first.ID, Completion{Outcome: CompletionApplyFailed}))
	retry, err := service.StartIfChanged(t.Context(), "app", "retry", desiredServices("api"), true, StartOptions{ManualRetry: true, TargetServices: desiredServices("api").Compose.Services.Names()})
	require.NoError(t, err)
	require.ErrorIs(t, service.Complete(t.Context(), first.ID, Completion{
		Outcome: CompletionApplyFailed,
	}), deploymentstore.ErrNotRunning)
	require.NoError(t, service.Complete(t.Context(), retry.ID, Completion{Outcome: CompletionSucceeded}))
}

func TestCompleteRollsBackEveryTransactionalParticipant(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, db storage.Database)
	}{
		{
			name: "lifecycle persistence failure",
			setup: func(t *testing.T, db storage.Database) {
				_, err := db.Exec(t.Context(), `CREATE TRIGGER reject_attempt_completion BEFORE UPDATE ON deployment_attempts
					WHEN NEW.status <> 'running' BEGIN SELECT RAISE(ABORT, 'attempt persistence failed'); END`)
				require.NoError(t, err)
			},
		},
		{
			name: "baseline persistence failure",
			setup: func(t *testing.T, db storage.Database) {
				_, err := db.Exec(t.Context(), `CREATE TRIGGER reject_baseline BEFORE INSERT ON desired_snapshots
					BEGIN SELECT RAISE(ABORT, 'baseline persistence failed'); END`)
				require.NoError(t, err)
			},
		},
		{
			name: "event publication failure",
			setup: func(t *testing.T, db storage.Database) {
				_, err := db.Exec(t.Context(), `CREATE TRIGGER reject_completion_event BEFORE INSERT ON outbox_events
					WHEN NEW.event_type='DeploySuccess' BEGIN SELECT RAISE(ABORT, 'event publication failed'); END`)
				require.NoError(t, err)
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			db, service, bus := openService(t)
			subscribe(t, db, bus, events.TypeNameDeploySuccess)
			attempt, err := service.StartIfChanged(t.Context(), "app", "commit", desiredServices("api"), true, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()})
			require.NoError(t, err)

			testCase.setup(t, db)
			require.Error(t, service.Complete(t.Context(), attempt.ID, Completion{Outcome: CompletionSucceeded}))

			stored, err := deploymentstore.NewStore(db).Get(t.Context(), attempt.DeploymentID)
			require.NoError(t, err)
			assert.Equal(t, deploymentmodel.Running, stored.Status)
			require.Len(t, stored.Attempts, 1)
			assert.Equal(t, deploymentmodel.Running, stored.Attempts[0].Status)
			_, err = deploymentstore.NewStore(db).BaselineDeploymentID(t.Context(), "app")
			assert.ErrorIs(t, err, deploymentstore.ErrNotFound)
			assert.Empty(t, publications(t, db, events.TypeNameDeploySuccess))
		})
	}
}

func TestCompleteJoinsExistingTransaction(t *testing.T) {
	db, service, _ := openService(t)
	attempt, err := service.StartIfChanged(t.Context(), "app", "commit", desiredServices("api"), true, StartOptions{TargetServices: desiredServices("api").Compose.Services.Names()})
	require.NoError(t, err)

	err = db.WithinTransaction(t.Context(), func(ctx context.Context) error {
		if completeErr := service.Complete(ctx, attempt.ID, Completion{Outcome: CompletionSucceeded}); completeErr != nil {
			return completeErr
		}
		return errors.New("outer transaction failed")
	})
	require.Error(t, err)
	stored, err := deploymentstore.NewStore(db).Get(t.Context(), attempt.DeploymentID)
	require.NoError(t, err)
	assert.Equal(t, deploymentmodel.Running, stored.Status)
	assert.Empty(t, publications(t, db, events.TypeNameDeploySuccess))
}
