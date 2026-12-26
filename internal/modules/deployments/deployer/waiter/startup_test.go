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
				ctrl := gomock.NewController(t)
				manager := swarm.NewMockServiceManager(ctrl)
				var nodes swarm.NodeManager
				started := time.Now()
				api := testReplicatedService("api", "api-id", 1, started, "api:2")
				if tc.global {
					api = testGlobalService("api", "api-id", 1, started)
					nodeManager := swarm.NewMockNodeManager(ctrl)
					nodeManager.EXPECT().List(gomock.Any()).Return([]swarm.Node{
						{ID: "node-1", Availability: "active", Status: "ready"},
					}, nil).AnyTimes()
					nodes = nodeManager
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
					desired := swarm.TaskStateRunning
					if tc.global {
						desired = swarm.TaskStateShutdown
					}
					task := testTask(fmt.Sprint("failed-", elapsed), 1, desired, tc.state, time.Now())
					task.Node, task.Error = "node-1", tc.diagnostic
					task.Spec = swarm.NewTaskSpec(api.ServiceSpec.TaskTemplate)
					return []swarm.ServiceTask{task}, nil
				}).AnyTimes()
				manager.EXPECT().ListTasks(gomock.Any(), healthy.ID).
					Return(testRunningTasks(1, started), nil).AnyTimes()
				manager.EXPECT().ListTasks(gomock.Any(), worker.ID).Return(nil, nil).AnyTimes()
				waiter := NewServiceWaiter(manager, nodes, 5*time.Second, 10*time.Minute)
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
				assert.Empty(t, failed)
			}
		})
	}
}

func TestStartupFailureBudgetKeepsRecoveryBoundaryAfterReady(t *testing.T) {
	service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
	state := waitState{}
	a := testTask("a", 1, swarm.TaskStateShutdown, swarm.TaskStateRejected, serviceWaitTestTime)
	a.Spec = swarm.NewTaskSpec(service.ServiceSpec.TaskTemplate)

	progress := runningServiceProgress(ServiceProgress{Name: "api", State: ServicePending, Desired: 1}, service,
		[]swarm.ServiceTask{a}, services.VerifyNewGeneration, service.CreatedAt, nil)
	_, exhausted := state.observeStartupFailures(service, progress, serviceWaitTestTime)
	require.Empty(t, exhausted)

	b := testTask("b", 1, swarm.TaskStateRunning, swarm.TaskStateRunning, serviceWaitTestTime.Add(10*time.Second))
	b.Spec = a.Spec
	progress = runningServiceProgress(ServiceProgress{Name: "api", State: ServicePending, Desired: 1}, service,
		[]swarm.ServiceTask{a, b}, services.VerifyNewGeneration, service.CreatedAt, nil)
	require.Equal(t, ServiceReady, progress.State)
	_, exhausted = state.observeStartupFailures(service, progress, serviceWaitTestTime.Add(10*time.Second))
	require.Empty(t, exhausted)

	b.DesiredState, b.CurrentState = swarm.TaskStateShutdown, swarm.TaskStateShutdown
	c := testTask("c", 1, swarm.TaskStateRunning, swarm.TaskStatePreparing, serviceWaitTestTime.Add(11*time.Second))
	c.Spec = a.Spec
	progress = runningServiceProgress(ServiceProgress{Name: "api", State: ServicePending, Desired: 1}, service,
		[]swarm.ServiceTask{a, b, c}, services.VerifyNewGeneration, service.CreatedAt, nil)
	_, exhausted = state.observeStartupFailures(service, progress, serviceWaitTestTime.Add(11*time.Second))
	require.Empty(t, exhausted)

	c.DesiredState, c.CurrentState = swarm.TaskStateShutdown, swarm.TaskStateRejected
	progress = runningServiceProgress(ServiceProgress{Name: "api", State: ServicePending, Desired: 1}, service,
		[]swarm.ServiceTask{a, b, c}, services.VerifyNewGeneration, service.CreatedAt, nil)
	_, exhausted = state.observeStartupFailures(service, progress, serviceWaitTestTime.Add(41*time.Second))
	assert.Empty(t, exhausted, "the first failure after recovery must start a new budget")
}

func TestStartupFailureBudgetIgnoresConfirmedMissingGlobalNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ctrl := gomock.NewController(t)
		manager := swarm.NewMockServiceManager(ctrl)
		nodes := swarm.NewMockNodeManager(ctrl)
		service := testGlobalService("agent", "agent-id", 1, start)
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), service.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			task := testGlobalStartupTask(service, fmt.Sprint(time.Since(start)), "removed-node",
				swarm.TaskStateRunning, swarm.TaskStateRejected, time.Now())
			return []swarm.ServiceTask{task}, nil
		}).AnyTimes()
		nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{}, nil).AnyTimes()

		_, err := NewServiceWaiter(manager, nodes, 5*time.Second, 35*time.Second).Wait(t.Context(),
			ServiceWaitRequest{StackName: "app", ServiceNames: []string{"agent"}})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.NotErrorIs(t, err, ErrRepeatedTaskFailures)
	})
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
				assert.Equal(t, elapsed == 60*time.Second, len(failed) != 0)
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
				assert.Equal(t, elapsed == 40*time.Second, len(failed) != 0,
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

func TestStartupBudgetGlobalServiceNodes(t *testing.T) {
	const diagnostic = "No such image: agent:1"
	for _, tc := range []struct {
		name        string
		node        swarm.Node
		zeroDesired bool
		nodeErr     bool
		wantFail    bool
		wantWait    time.Duration
		wantError   error
	}{
		{
			name:     "eligible node matching placement constraint",
			node:     swarm.Node{ID: "node-1", Availability: "active", Status: "ready", Labels: map[string]string{"zone": "east"}},
			wantFail: true,
			wantWait: 30 * time.Second,
		},
		{
			name:        "new global service with only shutdown rejections and zero desired tasks",
			node:        swarm.Node{ID: "node-1", Availability: "active", Status: "ready", Labels: map[string]string{"zone": "east"}},
			zeroDesired: true,
			wantFail:    true,
			wantWait:    30 * time.Second,
		},
		{
			name:     "ineligible node label mismatch",
			node:     swarm.Node{ID: "node-1", Availability: "active", Status: "ready", Labels: map[string]string{"zone": "west"}},
			wantWait: 45 * time.Second,
		},
		{
			name:     "drained matching node",
			node:     swarm.Node{ID: "node-1", Availability: "drain", Status: "ready", Labels: map[string]string{"zone": "east"}},
			wantWait: 45 * time.Second,
		},
		{
			name:     "down matching node",
			node:     swarm.Node{ID: "node-1", Availability: "active", Status: "down", Labels: map[string]string{"zone": "east"}},
			wantWait: 45 * time.Second,
		},
		{
			name:      "node lookup unavailable",
			nodeErr:   true,
			wantWait:  time.Minute,
			wantError: context.DeadlineExceeded,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctrl := gomock.NewController(t)
				manager := swarm.NewMockServiceManager(ctrl)
				nodes := swarm.NewMockNodeManager(ctrl)
				api := testGlobalService("api", "api-id", 1, start)
				if tc.zeroDesired {
					api.DesiredTasks, api.RunningTasks = 0, 0
				}
				api.ServiceSpec.TaskTemplate.Placement = &dockerswarm.Placement{
					Constraints: []string{"node.labels.zone == east"},
				}
				manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api}, nil).AnyTimes()
				manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
					elapsed := time.Since(start)
					if !tc.wantFail && tc.wantError == nil && elapsed >= 45*time.Second {
						running := testRunningTasks(1, time.Now(), api.ServiceSpec.TaskTemplate)
						running[0].Slot = 0
						running[0].Node = "node-2"
						return running, nil
					}
					task := testTask("rejected-"+elapsed.String(), 0, swarm.TaskStateShutdown, swarm.TaskStateRejected, time.Now())
					task.Node, task.Error = "node-1", diagnostic
					task.Spec = swarm.NewTaskSpec(api.ServiceSpec.TaskTemplate)
					return []swarm.ServiceTask{task}, nil
				}).AnyTimes()
				nodes.EXPECT().List(gomock.Any()).DoAndReturn(func(context.Context) ([]swarm.Node, error) {
					if tc.nodeErr {
						return nil, temporaryDockerError()
					}
					return []swarm.Node{tc.node}, nil
				}).AnyTimes()

				result, err := NewServiceWaiter(manager, nodes, 5*time.Second, time.Minute).Wait(t.Context(), ServiceWaitRequest{
					StackName: "app", ServiceNames: []string{"api"},
				})
				assert.Equal(t, tc.wantWait, time.Since(start))
				if tc.wantError != nil {
					require.ErrorIs(t, err, tc.wantError)
					assert.NotErrorIs(t, err, ErrRepeatedTaskFailures)
					assert.NotErrorIs(t, err, ErrConvergenceFailed)
					assert.Empty(t, result.FailedTasks)
					assert.Equal(t, []string{"api"}, result.UnresolvedServices)
					return
				}
				if !tc.wantFail {
					require.NoError(t, err)
					assert.Empty(t, result.UnresolvedServices)
					return
				}
				require.ErrorIs(t, err, ErrConvergenceFailed)
				require.ErrorIs(t, err, ErrRepeatedTaskFailures)
				assert.ErrorIs(t, err, swarm.ErrImageNotFound)
				assert.Equal(t, []string{"api"}, result.UnresolvedServices)
				require.Len(t, result.FailedTasks, 1)
				assert.Equal(t, "rejected-30s", result.FailedTasks[0].FailedTaskID)
			})
		})
	}
}

func TestStartupBudgetIncompletePollStillObservesRemainingInstances(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		manager := swarm.NewMockServiceManager(gomock.NewController(t))
		api := testReplicatedService("api", "api-id", 2, start, "api:2")
		worker := testReplicatedService("worker", "worker-id", 1, start, "api:2")
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api, worker}, nil).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			elapsed := time.Since(start)
			now := time.Now()
			switch {
			case elapsed >= 40*time.Second:
				return testRunningTasks(2, now, api.ServiceSpec.TaskTemplate), nil
			case elapsed == 35*time.Second:
				slot1 := testTask("s1-run-35s", 1, swarm.TaskStateRunning, swarm.TaskStateRunning, now)
				slot2 := testTask("s2-fail-35s", 2, swarm.TaskStateShutdown, swarm.TaskStateRejected, now)
				slot2.Error = "error from registry: HTTP 503"
				return []swarm.ServiceTask{slot1, slot2}, nil
			case elapsed == 30*time.Second:
				slot1 := testTask("s1-fail-30s", 1, swarm.TaskStateShutdown, swarm.TaskStateRejected, now)
				slot1.Error = "error from registry: HTTP 503"
				slot2 := testTask("s2-run-30s", 2, swarm.TaskStateRunning, swarm.TaskStateRunning, now)
				return []swarm.ServiceTask{slot1, slot2}, nil
			default:
				slot1 := testTask("s1-fail-"+elapsed.String(), 1, swarm.TaskStateShutdown, swarm.TaskStateRejected, now)
				slot1.Error = "error from registry: HTTP 503"
				slot2 := testTask("s2-fail-"+elapsed.String(), 2, swarm.TaskStateShutdown, swarm.TaskStateRejected, now)
				slot2.Error = "error from registry: HTTP 503"
				return []swarm.ServiceTask{slot1, slot2}, nil
			}
		}).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), worker.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			elapsed := time.Since(start)
			switch {
			case elapsed == 30*time.Second:
				return nil, temporaryDockerError()
			case elapsed >= 40*time.Second:
				return testRunningTasks(1, time.Now(), worker.ServiceSpec.TaskTemplate), nil
			default:
				return []swarm.ServiceTask{testTask("worker-prep", 1, swarm.TaskStateRunning, swarm.TaskStatePreparing, start)}, nil
			}
		}).AnyTimes()

		result, err := NewServiceWaiter(manager, nil, 5*time.Second, time.Minute).Wait(t.Context(), ServiceWaitRequest{
			StackName: "app", ServiceNames: []string{"api", "worker"},
		})
		require.NoError(t, err)
		assert.Empty(t, result.UnresolvedServices)
		assert.Equal(t, 40*time.Second, time.Since(start))
	})
}

func TestStartupBudgetGlobalRestartDelay(t *testing.T) {
	for _, tc := range []struct {
		healthyNodes int
		state        swarm.TaskState
	}{
		{0, swarm.TaskStateNew},
		{1, swarm.TaskStateNew},
		{0, swarm.TaskStateRejected},
		{1, swarm.TaskStateRejected},
	} {
		t.Run(fmt.Sprintf("%d_%s", tc.healthyNodes, tc.state), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctrl := gomock.NewController(t)
				manager := swarm.NewMockServiceManager(ctrl)
				nodes := swarm.NewMockNodeManager(ctrl)
				api := testGlobalService("api", "global-id", uint64(tc.healthyNodes), start)
				manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api}, nil).AnyTimes()
				nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{{ID: "restart", Availability: "active", Status: "ready"}}, nil).AnyTimes()
				manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
					elapsed := time.Since(start)
					rejection := elapsed.Truncate(10 * time.Second)
					failed := testGlobalStartupTask(api, rejection.String(), "restart", swarm.TaskStateShutdown, swarm.TaskStateRejected, start.Add(rejection))
					const diagnostic = "No such image: agent:1"
					failed.Error = diagnostic
					replacement := testGlobalStartupTask(api, "next-"+rejection.String(), "restart", swarm.TaskStateReady, tc.state,
						failed.CreatedAt.Add(time.Nanosecond))
					if tc.state == swarm.TaskStateRejected {
						replacement.Error = diagnostic
					}
					tasks := []swarm.ServiceTask{failed, replacement}
					if tc.healthyNodes != 0 {
						tasks = append(tasks, testGlobalStartupTask(api, "healthy", "healthy", swarm.TaskStateRunning, swarm.TaskStateRunning, start))
					}
					return tasks, nil
				}).AnyTimes()
				result, err := NewServiceWaiter(manager, nodes, 5*time.Second, time.Minute).Wait(t.Context(),
					ServiceWaitRequest{StackName: "app", ServiceNames: []string{"api"}})
				require.ErrorIs(t, err, ErrRepeatedTaskFailures)
				require.Len(t, result.FailedTasks, 1)
				assert.Equal(t, uint64(tc.healthyNodes+1), result.FailedTasks[0].Desired)
				assert.Equal(t, 30*time.Second, time.Since(start))
			})
		})
	}
}

func TestGlobalRestartDelayWaitsForHealthyReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ctrl := gomock.NewController(t)
		manager := swarm.NewMockServiceManager(ctrl)
		nodes := swarm.NewMockNodeManager(ctrl)
		api := testGlobalService("api", "global-id", 1, start)
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api}, nil).AnyTimes()
		nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{{ID: "restart", Availability: "active", Status: "ready"}}, nil).MinTimes(1)
		manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			failed := testGlobalStartupTask(api, "rejected", "restart", swarm.TaskStateShutdown, swarm.TaskStateRejected, start)
			replacement := testGlobalStartupTask(api, "replacement", "restart", swarm.TaskStateReady, swarm.TaskStateNew,
				start.Add(time.Nanosecond))
			if time.Since(start) >= 90*time.Second {
				replacement.DesiredState, replacement.CurrentState = swarm.TaskStateRunning, swarm.TaskStateRunning
			}
			healthy := testGlobalStartupTask(api, "healthy", "healthy", swarm.TaskStateRunning, swarm.TaskStateRunning, start)
			return []swarm.ServiceTask{healthy, failed, replacement}, nil
		}).AnyTimes()
		_, err := NewServiceWaiter(manager, nodes, 5*time.Second, 2*time.Minute).Wait(t.Context(),
			ServiceWaitRequest{StackName: "app", ServiceNames: []string{"api"}})
		require.NoError(t, err)
		assert.Equal(t, 90*time.Second, time.Since(start))
	})
}

func TestStartupBudgetGlobalRecoveryWithoutHistoricalFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ctrl := gomock.NewController(t)
		manager := swarm.NewMockServiceManager(ctrl)
		nodes := swarm.NewMockNodeManager(ctrl)
		api := testGlobalService("api", "global-id", 2, start)
		api.ServiceSpec.TaskTemplate.Placement = &dockerswarm.Placement{Constraints: []string{"node.labels.zone == east"}}
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api}, nil).AnyTimes()
		nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{{ID: "first", Availability: "active", Status: "ready",
			Labels: map[string]string{"zone": "east"}}}, nil).Times(3)
		manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			elapsed := time.Since(start)
			first := testGlobalStartupTask(api, "recovered", "first", swarm.TaskStateRunning, swarm.TaskStateRunning, start.Add(10*time.Second))
			switch elapsed {
			case 0, 5 * time.Second, 30 * time.Second:
				first = testGlobalStartupTask(api, elapsed.String(), "first", swarm.TaskStateShutdown, swarm.TaskStateRejected, time.Now())
			}
			second := testGlobalStartupTask(api, "second", "second", swarm.TaskStateRunning, swarm.TaskStatePreparing, start)
			if elapsed == 40*time.Second {
				second.CurrentState = swarm.TaskStateRunning
			}
			return []swarm.ServiceTask{first, second}, nil
		}).AnyTimes()
		_, err := NewServiceWaiter(manager, nodes, 5*time.Second, time.Minute).Wait(t.Context(),
			ServiceWaitRequest{StackName: "app", ServiceNames: []string{"api"}})
		require.NoError(t, err)
		assert.Equal(t, 40*time.Second, time.Since(start))
	})
}

func TestHealthyGlobalServiceDoesNotLookUpNodesForRejectedHistory(t *testing.T) {
	start := time.Now()
	ctrl := gomock.NewController(t)
	manager := swarm.NewMockServiceManager(ctrl)
	nodes := swarm.NewMockNodeManager(ctrl) // No NodeList call allowed for historical failures.
	api := testGlobalService("api", "global-id", 1, start)
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api}, nil)
	failed := testGlobalStartupTask(api, "old", "first", swarm.TaskStateShutdown, swarm.TaskStateRejected, start)
	running := testGlobalStartupTask(api, "new", "first", swarm.TaskStateRunning, swarm.TaskStateRunning, start.Add(time.Nanosecond))
	manager.EXPECT().ListTasks(gomock.Any(), api.ID).Return([]swarm.ServiceTask{failed, running}, nil)
	_, err := NewServiceWaiter(manager, nodes, 5*time.Second, time.Minute).Wait(t.Context(),
		ServiceWaitRequest{StackName: "app", ServiceNames: []string{"api"}})
	require.NoError(t, err)
}

func testGlobalStartupTask(
	service swarm.StackService, id, node string, desired, current swarm.TaskState, at time.Time,
) swarm.ServiceTask {
	task := testTask(id, 0, desired, current, at)
	task.Node = node
	task.Spec = swarm.NewTaskSpec(service.ServiceSpec.TaskTemplate)
	return task
}

func TestStartupBudgetRetainsDiagnosticsWhenRunningTaskFailsBehindReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		manager := swarm.NewMockServiceManager(gomock.NewController(t))
		api := testReplicatedService("api", "api-id", 2, start, "api:2")
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api}, nil).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			elapsed := time.Since(start)
			blocked := testTask("blocked", 2, swarm.TaskStateRunning, swarm.TaskStatePending, start)
			blocked.Error = "no suitable node (insufficient resources on 1 node)"
			first := testTask("running-then-failed", 1, swarm.TaskStateRunning, swarm.TaskStateRunning, start)
			if elapsed == 0 {
				return []swarm.ServiceTask{first, blocked}, nil
			}
			first.DesiredState, first.CurrentState = swarm.TaskStateShutdown, swarm.TaskStateFailed
			replacement := testTask("replacement", 1, swarm.TaskStateRunning, swarm.TaskStatePreparing, start.Add(5*time.Second))
			if elapsed < 35*time.Second {
				return []swarm.ServiceTask{replacement, first, blocked}, nil
			}
			replacement.DesiredState, replacement.CurrentState = swarm.TaskStateShutdown, swarm.TaskStateRejected
			replacement.Error = "No such image: api:2"
			next := testTask("next", 1, swarm.TaskStateRunning, swarm.TaskStatePreparing, start.Add(35*time.Second))
			return []swarm.ServiceTask{next, replacement, first, blocked}, nil
		}).AnyTimes()
		_, err := NewServiceWaiter(manager, nil, 5*time.Second, time.Minute).Wait(t.Context(),
			ServiceWaitRequest{StackName: "app", ServiceNames: []string{"api"}})
		require.ErrorIs(t, err, ErrRepeatedTaskFailures)
		assert.Equal(t, 35*time.Second, time.Since(start))
		causes := faults.Causes(err)
		require.Len(t, causes, 2)
		assert.Equal(t, faults.CodeImageNotFound, causes[0].Code)
		assert.Equal(t, faults.CodeNoSuitableNode, causes[1].Code)
	})
}

func TestStartupBudgetRetainsBothCausesBehindReplacements(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		manager := swarm.NewMockServiceManager(gomock.NewController(t))
		api := testReplicatedService("api", "api-id", 2, started, "api:2")
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api}, nil).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), api.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			tick := time.Since(started).Truncate(10 * time.Second)
			failedAt := started.Add(tick)
			var tasks []swarm.ServiceTask
			diagnostics := []string{"error from registry: unexpected HTTP status: 503 Service Unavailable", "No such image: api:2"}
			for i, diagnostic := range diagnostics {
				slot := i + 1
				failed := testTask(fmt.Sprintf("failed-%d-%s", slot, tick), slot,
					swarm.TaskStateShutdown, swarm.TaskStateRejected, failedAt)
				failed.Error = diagnostic
				next := testTask(fmt.Sprintf("next-%d-%s", slot, tick), slot, swarm.TaskStateRunning, swarm.TaskStatePreparing,
					failedAt.Add(time.Nanosecond))
				tasks = append(tasks, failed, next)
			}
			return tasks, nil
		}).AnyTimes()
		result, err := NewServiceWaiter(manager, nil, 5*time.Second, time.Minute).Wait(t.Context(),
			ServiceWaitRequest{StackName: "app", ServiceNames: []string{"api"}})
		require.ErrorIs(t, err, ErrRepeatedTaskFailures)
		assert.Equal(t, 30*time.Second, time.Since(started))
		require.Len(t, result.FailedTasks, 1)
		assert.Equal(t, "failed-1-30s", result.FailedTasks[0].FailedTaskID)
		causes := faults.Causes(err)
		require.Len(t, causes, 2)
		assert.Equal(t, faults.CodeImagePullFailed, causes[0].Code)
		assert.Equal(t, faults.CodeImageNotFound, causes[1].Code)
	})
}
