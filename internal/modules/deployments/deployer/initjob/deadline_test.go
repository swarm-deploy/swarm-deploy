package initjob

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/registry"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestStalledInitJobStopsAtParentDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := swarm.NewMockServiceManager(gomock.NewController(t))
		runner := &InitJobRunner{
			swarmService: &swarm.Swarm{Services: manager}, authManager: &registry.NopAuthManager{},
			metrics: &metrics.NopDeploys{}, pollInterval: time.Second, timeout: time.Hour,
			deleteTasks: make(chan initJobDeleteTask, 1),
		}
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
		defer cancel()
		manager.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).Return("job-id", nil)
		manager.EXPECT().ListTasks(gomock.Any(), "job-id").DoAndReturn(
			func(ctx context.Context, _ string) ([]swarm.ServiceTask, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			})
		started := time.Now()
		result, err := runner.Run(ctx, Spec{
			StackName: "app", ServiceName: "api", Job: compose.InitJob{Name: "stalled", Image: "alpine:3"},
		})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, Interrupted, result.Status)
		assert.False(t, result.LogsAvailable, "log collection must not detach from the expired attempt")
		assert.Equal(t, 15*time.Minute, time.Since(started))
		assert.Equal(t, "job-id", (<-runner.deleteTasks).serviceID)
	})
}

func TestInitJobCleanupFallbackHonorsExecutionDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := swarm.NewMockServiceManager(gomock.NewController(t))
		runner := &InitJobRunner{
			swarmService: &swarm.Swarm{Services: manager},
			deleteTasks:  make(chan initJobDeleteTask), // Full queue forces synchronous cleanup.
			deleteWake:   make(chan struct{}, 1),
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		manager.EXPECT().Remove(gomock.Any(), "job-id").DoAndReturn(func(ctx context.Context, _ string) error {
			<-ctx.Done()
			return ctx.Err()
		})
		started := time.Now()
		runner.enqueueDeleteTask(ctx, initJobDeleteTask{serviceID: "job-id"})
		assert.Equal(t, time.Second, time.Since(started), "retry delays cannot extend the parent deadline")
	})
}

func TestCancelledInitJobCleanupFallbackRequeuesForExistingWorker(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	runner := &InitJobRunner{
		swarmService: &swarm.Swarm{Services: manager},
		deleteTasks:  make(chan initJobDeleteTask, 1),
		deleteWake:   make(chan struct{}, 1),
	}
	// Keep the queue full until the fallback has failed under cancellation.
	runner.deleteTasks <- initJobDeleteTask{serviceID: "queued"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	removed := make(chan string, 2)
	manager.EXPECT().Remove(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, serviceID string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			removed <- serviceID
			return nil
		},
	).AnyTimes()

	runner.enqueueDeleteTask(ctx, initJobDeleteTask{serviceID: "fallback"})
	require.Len(t, runner.deleteOverflow, 1, "failed fallback must remain queued for cleanup")

	producersDone := make(chan struct{})
	workerDone := make(chan struct{})
	go func() {
		runner.RunCleanup(t.Context(), producersDone)
		close(workerDone)
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-removed:
		case <-time.After(time.Second):
			t.Fatal("existing cleanup worker did not remove both services")
		}
	}
	close(producersDone)
	select {
	case <-workerDone:
	case <-time.After(time.Second):
		t.Fatal("cleanup worker did not stop")
	}
}

func TestCleanupDrainsLastDeploymentAfterProducersStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := swarm.NewMockServiceManager(gomock.NewController(t))
		runner := NewInitJobRunner(&swarm.Swarm{Services: manager}, time.Second, time.Minute, &metrics.NopDeploys{})
		producersDone := make(chan struct{})
		manager.EXPECT().Remove(gomock.Any(), "first").DoAndReturn(func(ctx context.Context, _ string) error {
			<-producersDone
			return ctx.Err()
		})
		manager.EXPECT().Remove(gomock.Any(), "last").Return(nil)
		runner.enqueueDeleteTask(t.Context(), initJobDeleteTask{serviceID: "first"})
		go runner.RunCleanup(t.Context(), producersDone)
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		runner.enqueueDeleteTask(ctx, initJobDeleteTask{serviceID: "last"})
		close(producersDone)
		synctest.Wait()
	})
}

func TestCleanupDeadlineCancelsInFlightRemovalAndStopsQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := swarm.NewMockServiceManager(gomock.NewController(t))
		runner := NewInitJobRunner(&swarm.Swarm{Services: manager}, time.Second, time.Minute, &metrics.NopDeploys{})
		runner.enqueueDeleteTask(t.Context(), initJobDeleteTask{serviceID: "in-flight"})
		runner.enqueueDeleteTask(t.Context(), initJobDeleteTask{serviceID: "pending"})
		manager.EXPECT().Remove(gomock.Any(), "in-flight").DoAndReturn(func(ctx context.Context, _ string) error {
			<-ctx.Done()
			return ctx.Err()
		})
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		producersDone := make(chan struct{})
		close(producersDone)
		started := time.Now()
		runner.RunCleanup(ctx, producersDone)
		assert.Equal(t, time.Second, time.Since(started))
	})
}
