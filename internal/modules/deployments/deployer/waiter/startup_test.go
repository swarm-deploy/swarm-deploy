package waiter

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/services"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestRepeatedTaskFailuresEndWaitWithUnresolvedTargets(t *testing.T) {
	for _, tc := range []struct {
		name       string
		global     bool
		state      swarm.TaskState
		diagnostic string
	}{
		{"missing image", false, swarm.TaskStateRejected, "No such image: api:2"},
		{"application exit", false, swarm.TaskStateFailed, "process exited with code 1"},
		{"orphaned task", false, swarm.TaskStateOrphaned, "node unavailable"},
		{"global missing image", true, swarm.TaskStateRejected, "No such image: agent:1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				manager := swarm.NewMockServiceManager(gomock.NewController(t))
				started := time.Now()
				api := testReplicatedService("api", "api-id", 1, started, "api:2")
				if tc.global {
					api = testGlobalService("api", "api-id", 1, started)
				}
				healthy := testReplicatedService("healthy", "healthy-id", 1, started, "api:2")
				worker := testReplicatedService("worker", "worker-id", 1, started, "api:2")
				manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).
					Return([]swarm.StackService{api, healthy, worker}, nil).AnyTimes()
				manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
					elapsed := time.Since(started)
					// Swarm retries inside one Attempt; task IDs and empty history gaps
					// must not restart its failure budget.
					if elapsed%(10*time.Second) != 0 {
						return nil, nil
					}
					task := testTask(fmt.Sprint("failed-", elapsed), 1, swarm.TaskStateRunning, tc.state, time.Now())
					task.Node, task.Error = "node-1", tc.diagnostic
					task.Spec = swarm.NewTaskSpec(api.ServiceSpec.TaskTemplate)
					return []swarm.ServiceTask{task}, nil
				}).AnyTimes()
				manager.EXPECT().ListTasks(gomock.Any(), healthy.ID).
					Return(testRunningTasks(1, started), nil).AnyTimes()
				manager.EXPECT().ListTasks(gomock.Any(), worker.ID).Return(nil, nil).AnyTimes()
				waiter := NewServiceWaiter(manager, nil, 5*time.Second, 10*time.Minute)
				for range 2 {
					// A new Attempt gets a fresh observation budget even with the same waiter.
					started = time.Now()
					result, err := waiter.Wait(t.Context(), ServiceWaitRequest{
						StackName: "app", ServiceNames: []string{"api", "healthy", "worker"},
					})
					require.ErrorIs(t, err, ErrConvergenceFailed)
					require.ErrorIs(t, err, ErrRepeatedTaskFailures)
					assert.NotErrorIs(t, err, context.DeadlineExceeded)
					assert.Equal(t, 30*time.Second, time.Since(started))
					assert.Equal(t, []string{"api", "worker"}, result.UnresolvedServices)
					require.Len(t, result.FailedTasks, 1)
					assert.Equal(t, "failed-30s", result.FailedTasks[0].FailedTaskID)
					assert.ErrorContains(t, err, tc.diagnostic)
					if tc.state == swarm.TaskStateRejected {
						assert.ErrorIs(t, err, swarm.ErrImageNotFound)
						assert.Equal(t, []faults.Cause{{Code: faults.CodeImageNotFound, Summary: tc.diagnostic}}, faults.Causes(err))
					}
				}
			})
		})
	}
}

func TestStartupBudgetDoesNotMistakePendingOrRecoveryForFailure(t *testing.T) {
	for _, scenario := range []string{"slow first pull", "same failed task", "slow replacement", "recovered slot", "task lookup unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started := time.Now()
				api := testReplicatedService("api", "api-id", 2, started, "api:2")
				manager := swarm.NewMockServiceManager(gomock.NewController(t))
				manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api}, nil).AnyTimes()
				manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
					elapsed := time.Since(started)
					if elapsed >= 45*time.Second {
						return testRunningTasks(2, time.Now()), nil
					}
					task := testTask(fmt.Sprint(elapsed), 1, swarm.TaskStateRunning, swarm.TaskStateRejected, time.Now())
					switch scenario {
					case "slow first pull":
						task.CurrentState = swarm.TaskStatePreparing
					case "same failed task":
						task.ID = "same-task"
					case "slow replacement":
						if elapsed >= 20*time.Second {
							task.CurrentState = swarm.TaskStatePreparing
						}
					case "recovered slot":
						if elapsed == 20*time.Second {
							task.CurrentState = swarm.TaskStateRunning
						}
					case "task lookup unavailable":
						if elapsed >= 20*time.Second {
							return nil, temporaryDockerError()
						}
					}
					return []swarm.ServiceTask{task}, nil
				}).AnyTimes()
				result, err := NewServiceWaiter(manager, nil, 5*time.Second, time.Minute).Wait(t.Context(), ServiceWaitRequest{
					StackName: "app", ServiceNames: []string{"api"},
				})
				require.NoError(t, err)
				assert.Empty(t, result.UnresolvedServices)
				assert.Equal(t, 45*time.Second, time.Since(started))
			})
		})
	}
}

func TestStartupFailuresIgnoreIrrelevantTaskHistory(t *testing.T) {
	for _, scenario := range []string{"old generation", "old template", "removed slot", "drained global node", "running replacement"} {
		t.Run(scenario, func(t *testing.T) {
			service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
			if scenario == "drained global node" {
				service = testGlobalService("api", "api-id", 1, serviceWaitTestTime)
			}
			state := waitState{}
			for _, elapsed := range []time.Duration{0, 10 * time.Second, 30 * time.Second} {
				now := serviceWaitTestTime.Add(elapsed)
				task := testTask(fmt.Sprint(elapsed), 1, swarm.TaskStateShutdown, swarm.TaskStateRejected, now)
				task.Spec = swarm.NewTaskSpec(service.ServiceSpec.TaskTemplate)
				tasks := []swarm.ServiceTask{task}
				switch scenario {
				case "old generation":
					tasks[0].CreatedAt = service.CreatedAt.Add(-time.Second)
				case "old template":
					tasks[0].Spec = swarm.NewTaskSpec(dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Image: "api:old"}})
				case "removed slot":
					tasks[0].Slot = 2
				case "drained global node":
					tasks[0].Node = "drained-node"
					tasks[0].NodeInfo = &swarm.Node{ID: "drained-node", Availability: "drain", Status: "ready"}
				case "running replacement":
					tasks = append(tasks, testRunningTasks(1, now.Add(time.Second))...)
				}
				progress := evaluateService("api", swarm.StackService{}, service, tasks, false, dockerswarm.ServiceSpec{}, nil, services.UpdateGeneration{})
				_, failed := state.observeStartupFailures(service, progress, now)
				assert.Empty(t, failed.ID)
			}
		})
	}
}

func TestStartupFailureBudgetResetsWhenServiceGenerationChanges(t *testing.T) {
	for _, scenario := range []string{"recreated service", "new template", "new generation boundary"} {
		t.Run(scenario, func(t *testing.T) {
			service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
			state := waitState{}
			cutoff := service.CreatedAt
			for _, elapsed := range []time.Duration{0, 10 * time.Second, 30 * time.Second, 40 * time.Second, 60 * time.Second} {
				now := serviceWaitTestTime.Add(elapsed)
				if elapsed == 30*time.Second {
					switch scenario {
					case "recreated service":
						service.ID = "replacement-service"
					case "new template":
						service.ServiceSpec.TaskTemplate.ForceUpdate++
					case "new generation boundary":
						cutoff = now
					}
				}
				task := testTask(fmt.Sprint(elapsed), 1, swarm.TaskStateRunning, swarm.TaskStateRejected, now)
				task.Spec = swarm.NewTaskSpec(service.ServiceSpec.TaskTemplate)
				progress := runningServiceProgress(ServiceProgress{Name: "api", State: ServicePending, Desired: 1}, service,
					[]swarm.ServiceTask{task}, services.VerifyNewGeneration, cutoff, nil)
				_, failed := state.observeStartupFailures(service, progress, now)
				assert.Equal(t, elapsed == 60*time.Second, failed.ID != "")
			}
		})
	}
}

func TestStartupFailureBudgetIsPerReplicaOrNode(t *testing.T) {
	for _, global := range []bool{false, true} {
		t.Run(fmt.Sprint("global=", global), func(t *testing.T) {
			service := testReplicatedService("api", "api-id", 2, serviceWaitTestTime, "api:2")
			if global {
				service = testGlobalService("api", "api-id", 2, serviceWaitTestTime)
			}
			state := waitState{}
			for index, elapsed := range []time.Duration{0, 10 * time.Second, 30 * time.Second, 40 * time.Second} {
				now := serviceWaitTestTime.Add(elapsed)
				task := testTask(fmt.Sprint(elapsed), 2, swarm.TaskStateRunning, swarm.TaskStateRejected, now)
				task.Node = "node-2"
				task.Spec = swarm.NewTaskSpec(service.ServiceSpec.TaskTemplate)
				if index == 0 {
					task.Slot, task.Node = 1, "node-1"
				}
				progress := runningServiceProgress(ServiceProgress{Name: "api", State: ServicePending, Desired: 2}, service,
					[]swarm.ServiceTask{task}, services.VerifyNewGeneration, service.CreatedAt, nil)
				_, failed := state.observeStartupFailures(service, progress, now)
				assert.Equal(t, elapsed == 40*time.Second, failed.ID != "",
					"failure in another replica or node must not start this instance's budget")
			}
		})
	}
}

func TestTerminalSwarmFailureStillSuppressesRetryAlongsideStartupBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		api := testReplicatedService("api", "api-id", 1, started, "api:2")
		paused := testReplicatedService("paused", "paused-id", 1, started, "api:2")
		paused.UpdateStatus = &swarm.ServiceUpdateStatus{State: swarm.ServiceUpdateStatePaused, StartedAt: started}
		manager := swarm.NewMockServiceManager(gomock.NewController(t))
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api, paused}, nil).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), paused.ID).Return(nil, nil).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			return []swarm.ServiceTask{testTask(time.Since(started).String(), 1, swarm.TaskStateShutdown, swarm.TaskStateRejected, time.Now())}, nil
		}).AnyTimes()
		result, err := NewServiceWaiter(manager, nil, 5*time.Second, time.Minute).Wait(t.Context(), ServiceWaitRequest{
			StackName: "app", ServiceNames: []string{"api", "paused"},
		})
		require.ErrorIs(t, err, ErrConvergenceFailed)
		assert.NotErrorIs(t, err, ErrRepeatedTaskFailures)
		assert.ErrorContains(t, err, "service update is paused")
		assert.Equal(t, []string{"api", "paused"}, result.UnresolvedServices)
		assert.Equal(t, 30*time.Second, time.Since(started))
	})
}

func TestStartupBudgetWithPreparingReplacement(t *testing.T) {
	const diagnostic = "error from registry: unexpected HTTP status: 503 Service Unavailable"
	for _, tc := range []struct {
		name      string
		continued bool
		wantWait  time.Duration
	}{
		{"new rejections behind a preparing task", true, 30 * time.Second},
		{"unchanged rejection while replacement pulls slowly", false, 90 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				manager := swarm.NewMockServiceManager(gomock.NewController(t))
				api := testReplicatedService("api", "api-id", 1, start, "api:2")
				manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api}, nil).AnyTimes()
				manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
					elapsed := time.Since(start)
					rejection := elapsed.Truncate(10 * time.Second)
					if !tc.continued {
						rejection = min(rejection, 10*time.Second)
					}
					failed := testTask("rejected-"+rejection.String(), 1, swarm.TaskStateShutdown, swarm.TaskStateRejected, start.Add(rejection))
					failed.Error = diagnostic
					state := swarm.TaskStatePreparing
					if elapsed >= 90*time.Second {
						state = swarm.TaskStateRunning
					}
					replacement := testTask("replacement-"+rejection.String(), 1, swarm.TaskStateRunning, state,
						failed.CreatedAt.Add(time.Nanosecond))
					return []swarm.ServiceTask{replacement, failed}, nil
				}).AnyTimes()
				result, err := NewServiceWaiter(manager, nil, 5*time.Second, 10*time.Minute).Wait(t.Context(), ServiceWaitRequest{
					StackName: "app", ServiceNames: []string{"api"},
				})
				assert.Equal(t, tc.wantWait, time.Since(start))
				if !tc.continued {
					require.NoError(t, err)
					assert.Empty(t, result.UnresolvedServices)
					return
				}
				require.ErrorIs(t, err, ErrRepeatedTaskFailures)
				require.ErrorIs(t, err, ErrConvergenceFailed)
				assert.Equal(t, []faults.Cause{{Code: faults.CodeImagePullFailed, Summary: "Docker could not pull the image."}}, faults.Causes(err))
				assert.Equal(t, []string{"api"}, result.UnresolvedServices)
				require.Len(t, result.FailedTasks, 1)
				assert.Equal(t, "rejected-30s", result.FailedTasks[0].FailedTaskID)
			})
		})
	}
}

func TestStartupBudgetCannotCompleteWithIncompletePoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		manager := swarm.NewMockServiceManager(gomock.NewController(t))
		api := testReplicatedService("api", "api-id", 1, start, "api:2")
		worker := testReplicatedService("worker", "worker-id", 1, start, "api:2")
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api, worker}, nil).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			failed := testTask("rejected-"+time.Since(start).String(), 1, swarm.TaskStateShutdown, swarm.TaskStateRejected, time.Now())
			failed.Error = "error from registry: HTTP 503"
			return []swarm.ServiceTask{failed}, nil
		}).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), worker.ID).Return(nil, temporaryDockerError()).AnyTimes()
		result, err := NewServiceWaiter(manager, nil, 5*time.Second, time.Minute).Wait(t.Context(), ServiceWaitRequest{
			StackName: "app", ServiceNames: []string{"api", "worker"},
		})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.NotErrorIs(t, err, ErrRepeatedTaskFailures)
		assert.NotErrorIs(t, err, ErrConvergenceFailed)
		assert.Empty(t, result.FailedTasks)
		assert.Equal(t, []string{"api", "worker"}, result.UnresolvedServices)
		assert.Equal(t, time.Minute, time.Since(start))
	})
}

func TestStartupBudgetDoesNotCountOutOfOrderFailure(t *testing.T) {
	start := serviceWaitTestTime
	streak := serviceStartupFailures{instances: map[string]startupFailureStreak{}}
	failure := func(id string, offset time.Duration) services.ServiceTaskObservation {
		task := testTask(id, 1, swarm.TaskStateShutdown, swarm.TaskStateRejected, start.Add(offset))
		return services.ServiceTaskObservation{Latest: task, LastFailure: task}
	}
	assert.False(t, streak.observe("1", failure("newer", 10*time.Second), start.Add(10*time.Second)))
	assert.False(t, streak.observe("1", failure("older", 0), start.Add(40*time.Second)))
	assert.False(t, streak.observe("1", failure("newer", 10*time.Second), start.Add(45*time.Second)))
	assert.True(t, streak.observe("1", failure("fresh", 50*time.Second), start.Add(50*time.Second)))
}
