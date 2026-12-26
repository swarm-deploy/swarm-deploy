package controller

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/services"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/waiter"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

func TestTerminalFailureSuppressesTicksAcrossRestartButAllowsManualAndChangedDesired(t *testing.T) {
	db, service, bus := openService(t)
	subscribe(t, db, bus, events.TypeNameDeployFailed)
	desired := desiredServices("api")
	first, err := service.StartIfChanged(t.Context(), "app", "first", desired, true, StartOptions{TargetServices: desired.Compose.Services.Names()})
	require.NoError(t, err)
	require.NoError(t, service.Complete(t.Context(), first.ID, Completion{Outcome: CompletionConvergenceFailed}))
	for range 10 {
		// Recreating the lifecycle service simulates losing all process-local retry state.
		service = NewService(db, bus, WithClock(func() time.Time { return time.Now().Add(24 * time.Hour) }))
		skipped, err := service.StartIfChanged(t.Context(), "app", "unrelated-commit", desired, true, StartOptions{TargetServices: desired.Compose.Services.Names()})
		require.NoError(t, err)
		assert.Nil(t, skipped)
	}
	stored, err := deploymentstore.NewStore(db).Get(t.Context(), first.DeploymentID)
	require.NoError(t, err)
	assert.Equal(t, 1, stored.AttemptCount)
	assert.Len(t, publications(t, db, events.TypeNameDeployFailed), 1)
	retry, err := service.StartIfChanged(t.Context(), "app", "retry", desired, false, StartOptions{ManualRetry: true, TargetServices: desired.Compose.Services.Names()})
	require.NoError(t, err)
	require.NotNil(t, retry)
	assert.Equal(t, first.DeploymentID, retry.DeploymentID)
	assert.Equal(t, 2, retry.Number)
	require.NoError(t, service.Complete(t.Context(), retry.ID, Completion{Outcome: CompletionConvergenceFailed}))
	desired.Compose.Services[0].Image = "api:2"
	changed, err := service.StartIfChanged(t.Context(), "app", "changed", desired, false, StartOptions{TargetServices: desired.Compose.Services.Names()})
	require.NoError(t, err)
	require.NotNil(t, changed)
	assert.NotEqual(t, first.DeploymentID, changed.DeploymentID)
	assert.Equal(t, 1, changed.Number)
}

func TestAutomaticRetryBackoffIsCappedAndPersistsAcrossRestart(t *testing.T) {
	for _, completion := range []Completion{
		{Outcome: CompletionVerificationInterrupted},
		{Outcome: CompletionProcessInterrupted},
		{Outcome: CompletionApplyFailed, Diagnostic: errors.New("database read failed"), Retryable: true},
		{Outcome: CompletionConvergenceFailed, Diagnostic: swarm.ErrImageNotFound, Retryable: true},
	} {
		t.Run(string(completion.Outcome), func(t *testing.T) {
			now := time.Now().UTC()
			clock := func() time.Time { return now }
			db, service, bus := openService(t, WithClock(clock))
			desired := desiredServices("api")
			attempt, err := service.StartIfChanged(t.Context(), "app", "first", desired, true, StartOptions{TargetServices: desired.Compose.Services.Names()})
			require.NoError(t, err)
			for number := 1; number <= 20; number++ {
				require.NotNil(t, attempt)
				assert.Equal(t, number, attempt.Number)
				options, optionsErr := (&Controller{lifecycle: service}).stackOptions(t.Context(), *attempt, false)
				require.NoError(t, optionsErr)
				assert.False(t, options.RetryFailedUpdates, "automatic retry must not replace a terminal Swarm generation")
				require.NoError(t, service.Complete(t.Context(), attempt.ID, completion))
				service = NewService(db, bus, WithClock(clock))
				for range 3 {
					skipped, err := service.StartIfChanged(t.Context(), "app", "tick", desired, false, StartOptions{TargetServices: desired.Compose.Services.Names()})
					require.NoError(t, err)
					assert.Nil(t, skipped)
				}
				delay := automaticRetryDelay
				for i := 1; i < number && delay < maximumRetryDelay; i++ {
					delay = min(delay*2, maximumRetryDelay)
				}
				now = now.Add(delay)
				attempt, err = service.StartIfChanged(t.Context(), "app", "tick", desired, false, StartOptions{TargetServices: desired.Compose.Services.Names()})
				require.NoError(t, err)
			}
			require.NotNil(t, attempt, "transient errors must remain retryable after many attempts")
			require.NoError(t, service.Complete(t.Context(), attempt.ID, completion))
			manual, err := service.StartIfChanged(t.Context(), "app", "manual", desired, false, StartOptions{ManualRetry: true, TargetServices: desired.Compose.Services.Names()})
			require.NoError(t, err)
			require.NotNil(t, manual)
			assert.Equal(t, 22, manual.Number)
			options, err := (&Controller{lifecycle: service}).stackOptions(t.Context(), *manual, true)
			require.NoError(t, err)
			assert.True(t, options.RetryFailedUpdates, "manual retry may replace an exhausted Swarm generation")
			require.NoError(t, service.Complete(t.Context(), manual.ID, Completion{Outcome: CompletionSucceeded}))
			stored, _, err := deploymentstore.NewStore(db).Latest(t.Context(), "app")
			require.NoError(t, err)
			assert.Equal(t, deploymentmodel.Succeeded, stored.Status)
		})
	}
}

func TestFailureRetryEligibility(t *testing.T) {
	for _, tc := range []struct {
		name          string
		outcome       CompletionOutcome
		diagnostic    error
		explicitRetry bool
		retry         bool
	}{
		{name: "unclassified apply", outcome: CompletionApplyFailed, diagnostic: errors.New("invalid service")},
		{name: "pre-apply preparation", outcome: CompletionApplyFailed, diagnostic: errors.New("database read failed"), explicitRetry: true, retry: true},
		{name: "unclassified init job", outcome: CompletionInitJobFailed, diagnostic: errors.New("exit 1")},
		{name: "unclassified cleanup", outcome: CompletionCleanupFailed, diagnostic: errors.New("invalid operation")},
		{name: "sanitized metadata deadline", outcome: CompletionApplyFailed, diagnostic: faults.SanitizeError(fmt.Errorf("private request: %w", context.DeadlineExceeded), "metadata lookup failed"), retry: true},
		{name: "sanitized temporary metadata", outcome: CompletionApplyFailed, diagnostic: faults.SanitizeError(fmt.Errorf("private request: %w", &net.DNSError{Err: "private value", IsTemporary: true}), "metadata lookup failed"), retry: true},
		{name: "temporary apply", outcome: CompletionApplyFailed, diagnostic: retryTestTemporaryError{}, retry: true},
		{name: "temporary init job", outcome: CompletionInitJobFailed, diagnostic: retryTestTemporaryError{}, retry: true},
		{name: "external update waiting for active tasks", outcome: CompletionApplyFailed, diagnostic: retryTestBusyError, retry: true},
		{name: "external update requiring operator action", outcome: CompletionApplyFailed, diagnostic: retryTestBlockedError},
		{name: "terminal missing image", outcome: CompletionConvergenceFailed, diagnostic: swarm.ErrImageNotFound},
		{name: "startup budget missing image", outcome: CompletionConvergenceFailed, diagnostic: swarm.ErrImageNotFound, explicitRetry: true, retry: true},
		{name: "temporary cause cannot override terminal failure", outcome: CompletionConvergenceFailed, diagnostic: retryTestTemporaryError{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			db, service, bus := openService(t, WithClock(func() time.Time { return now }))
			desired := desiredServices("api")
			attempt, err := service.StartIfChanged(t.Context(), "app", "first", desired, true, StartOptions{TargetServices: desired.Compose.Services.Names()})
			require.NoError(t, err)
			completion := Completion{Outcome: tc.outcome, Diagnostic: tc.diagnostic, Retryable: tc.explicitRetry}
			if tc.outcome == CompletionCleanupFailed {
				completion.ObservedAt = &now
			}
			require.NoError(t, service.Complete(t.Context(), attempt.ID, completion))
			stored, err := deploymentstore.NewStore(db).GetAttempt(t.Context(), attempt.ID)
			require.NoError(t, err)
			assert.Equal(t, tc.retry, stored.Retryable)
			service = NewService(db, bus, WithClock(func() time.Time { return now }))
			now = now.Add(2 * time.Hour)
			next, err := service.StartIfChanged(t.Context(), "app", "tick", desired, false, StartOptions{TargetServices: desired.Compose.Services.Names()})
			require.NoError(t, err)
			if tc.retry {
				require.NotNil(t, next)
				assert.Equal(t, 2, next.Number)
			} else {
				assert.Nil(t, next)
			}
		})
	}
}

func TestStartupBudgetFailurePreservesObligationsUntilRetryOrChangedDesired(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprint("changed desired=", changed), func(t *testing.T) {
			now := time.Now().UTC()
			db, lifecycle, bus := openService(t, WithClock(func() time.Time { return now }))
			subscribe(t, db, bus, events.TypeNameDeployFailed, events.TypeNameDeploySuccess)
			desired := desiredServices("api", "worker", "healthy")
			options := StartOptions{TargetServices: desired.Compose.Services.Names()}
			first, err := lifecycle.StartIfChanged(t.Context(), "app", "one", desired, true, options)
			require.NoError(t, err)
			generation := deploymentmodel.UpdateGeneration{ServiceID: "worker-id", After: now, Mode: deploymentmodel.VerifyNewGeneration}
			_, err = lifecycle.RecordUpdateGeneration(t.Context(), first.ID, "worker", generation)
			require.NoError(t, err)
			require.NoError(t, lifecycle.Complete(t.Context(), first.ID, Completion{
				Outcome: CompletionConvergenceFailed, Retryable: true,
				Diagnostic:   fmt.Errorf("%w: %w: %w", waiter.ErrConvergenceFailed, waiter.ErrRepeatedTaskFailures, swarm.ErrImageNotFound),
				Verification: deploymentmodel.Verification{Known: true, UnresolvedServices: []string{"api", "worker"}},
			}))
			store := deploymentstore.NewStore(db)
			failed, err := store.GetAttempt(t.Context(), first.ID)
			require.NoError(t, err)
			assert.Equal(t, deploymentmodel.StageFailed, failed.VerificationStatus)
			assert.True(t, failed.Retryable)
			_, err = store.BaselineDeploymentID(t.Context(), "app")
			assert.ErrorIs(t, err, deploymentstore.ErrNotFound)
			assert.Empty(t, publications(t, db, events.TypeNameDeploySuccess))
			assert.Len(t, publications(t, db, events.TypeNameDeployFailed), 1)

			// A fresh Git commit with the same effective desired state still observes backoff.
			lifecycle = NewService(db, bus, WithClock(func() time.Time { return now }))
			now = now.Add(automaticRetryDelay - time.Nanosecond)
			next, err := lifecycle.StartIfChanged(t.Context(), "app", "unrelated-commit", desired, false, options)
			require.NoError(t, err)
			require.Nil(t, next)
			if changed {
				desired.Compose.Services[0].Image = "api:fixed"
			} else {
				now = now.Add(time.Nanosecond)
			}
			next, err = lifecycle.StartIfChanged(t.Context(), "app", "next", desired, false, options)
			require.NoError(t, err)
			require.NotNil(t, next)
			if changed {
				assert.NotEqual(t, first.DeploymentID, next.DeploymentID)
				assert.Equal(t, 1, next.Number)
			} else {
				assert.Equal(t, first.DeploymentID, next.DeploymentID)
				assert.Equal(t, 2, next.Number)
			}
			stored, err := store.Get(t.Context(), next.DeploymentID)
			require.NoError(t, err)
			assert.Equal(t, []string{"api", "worker"}, stored.Verification.UnresolvedServices)
			assert.Equal(t, generation, stored.Verification.Generations["worker"])
			historical, err := store.GetAttempt(t.Context(), first.ID)
			require.NoError(t, err)
			assert.Equal(t, failed, historical)
			assert.Len(t, publications(t, db, events.TypeNameDeployFailed), 1)
		})
	}
}

var (
	retryTestBlockedError = fmt.Errorf("apply stack: %w: service web requires zero replicas", services.ErrUpdateBlocked)
	retryTestBusyError    = fmt.Errorf("apply stack: %w: %w", services.ErrUpdateDeferred,
		fmt.Errorf("%w: service job still has active tasks", services.ErrUpdateBlocked))
)

type retryTestTemporaryError struct{}

func (retryTestTemporaryError) Error() string   { return "temporary unavailable" }
func (retryTestTemporaryError) Temporary() bool { return true }

func TestLegacyFailedDeploymentRetainsDiagnosticsOnRetry(t *testing.T) {
	db, lifecycle, _ := openService(t)
	store := deploymentstore.NewStore(db)
	desired := desiredServices("api")
	first, err := lifecycle.StartIfChanged(t.Context(), "app", "one", desired, true)
	require.NoError(t, err)
	observedAt := time.Now().UTC()
	require.NoError(t, lifecycle.Complete(t.Context(), first.ID, Completion{
		Outcome: CompletionCleanupFailed, Diagnostic: context.DeadlineExceeded, ObservedAt: &observedAt,
	}))
	// Legacy rows stored the terminal outcome only on the Deployment.
	_, err = db.Exec(t.Context(), "DELETE FROM deployment_attempts WHERE id = ?", first.ID)
	require.NoError(t, err)
	legacy, err := store.Get(t.Context(), first.DeploymentID)
	require.NoError(t, err)
	require.Empty(t, legacy.Attempts)
	require.True(t, legacy.Retryable)
	require.NotEmpty(t, legacy.ErrorDiagnostic)

	retry, err := lifecycle.StartIfChanged(t.Context(), "app", "one", desired, false, StartOptions{ManualRetry: true})
	require.NoError(t, err)
	require.NotNil(t, retry)
	assert.Equal(t, first.DeploymentID, retry.DeploymentID)
	assert.Equal(t, 2, retry.Number)

	current, err := store.Get(t.Context(), first.DeploymentID)
	require.NoError(t, err)
	require.Len(t, current.Attempts, 2)
	historical := current.Attempts[1]
	assert.Equal(t, 1, historical.Number)
	assert.Equal(t, deploymentmodel.Failed, historical.Status)
	assert.Equal(t, legacy.ErrorDiagnostic, historical.ErrorDiagnostic)
	assert.Equal(t, legacy.Retryable, historical.Retryable)
	require.NotNil(t, historical.ObservedAt)
	assert.True(t, observedAt.Equal(*historical.ObservedAt))
	assert.Empty(t, current.ErrorDiagnostic)
	assert.False(t, current.Retryable)
}
