package waiter

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

var serviceWaitTestTime = time.Date(2026, time.October, 31, 0, 0, 0, 0, time.UTC)

func TestInitialNonRestartingTaskFailureIsTerminal(t *testing.T) {
	exit := 23
	for _, tc := range []struct {
		name       string
		state      swarm.TaskState
		diagnostic string
		exitCode   *int
		faultCode  faults.Code
	}{
		{name: "nonzero exit code", state: swarm.TaskStateFailed, diagnostic: "task startup failed", exitCode: &exit},
		{name: "exit code unavailable", state: swarm.TaskStateFailed, diagnostic: "task startup failed"},
		{name: "image missing on worker", state: swarm.TaskStateRejected,
			diagnostic: "No such image: busybox:1.36", faultCode: faults.CodeImageNotFound},
		{name: "image reference missing from registry", state: swarm.TaskStateRejected,
			diagnostic: `failed to resolve reference "docker.io/library/busybox:1.36": docker.io/library/busybox:1.36: not found`,
			faultCode:  faults.CodeImageNotFound},
		{name: "image manifest missing from registry", state: swarm.TaskStateRejected,
			diagnostic: "manifest for busybox:1.36 not found: manifest unknown: manifest unknown",
			faultCode:  faults.CodeImageNotFound},
		{name: "pull denied", state: swarm.TaskStateRejected,
			diagnostic: "pull access denied for busybox, repository does not exist or may require 'docker login'"},
		{name: "pull authentication required", state: swarm.TaskStateRejected,
			diagnostic: "unauthorized: authentication required", faultCode: faults.CodeImagePullDenied},
		{name: "pull timeout", state: swarm.TaskStateRejected,
			diagnostic: `failed to resolve reference "docker.io/library/busybox:1.36": context deadline exceeded`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager := swarm.NewMockServiceManager(gomock.NewController(t))
			service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "busybox:1.36")
			service.ServiceSpec.TaskTemplate.RestartPolicy = &dockerswarm.RestartPolicy{Condition: dockerswarm.RestartPolicyConditionNone}
			task := testTask("failed-initial", 1, swarm.TaskStateShutdown, tc.state, serviceWaitTestTime.Add(time.Second))
			task.Spec = swarm.NewTaskSpec(service.ServiceSpec.TaskTemplate)
			task.ExitCode = tc.exitCode
			task.Error = tc.diagnostic
			manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil).AnyTimes()
			manager.EXPECT().ListTasks(gomock.Any(), service.ID).Return([]swarm.ServiceTask{task}, nil).AnyTimes()
			_, err := NewServiceWaiter(manager, nil, time.Millisecond, 20*time.Millisecond).Wait(t.Context(), ServiceWaitRequest{
				StackName: "app", ServiceNames: []string{"api"},
			})
			require.ErrorIs(t, err, ErrConvergenceFailed)
			assert.NotErrorIs(t, err, context.DeadlineExceeded)
			assert.ErrorContains(t, err, "id=failed-initial state="+string(tc.state))
			assert.ErrorContains(t, err, task.Error)
			assert.Equal(t, tc.faultCode == faults.CodeImageNotFound, errors.Is(err, swarm.ErrImageNotFound))
			var coded faults.Coded
			if tc.faultCode != "" {
				require.ErrorAs(t, err, &coded)
				assert.Equal(t, tc.faultCode, coded.FaultCode())
				assert.Equal(t, task.Error, coded.FaultSummary())
			} else {
				assert.NotErrorAs(t, err, &coded)
			}
			if tc.exitCode != nil {
				assert.ErrorContains(t, err, "exit_code=23")
			} else {
				assert.NotContains(t, err.Error(), "exit_code=")
			}
		})
	}
}

func TestServiceWaiterNewReplicatedServiceConvergesAndReportsTransitions(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testReplicatedService("api", "api-id", 3, serviceWaitTestTime, "api:2")
	manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{Stack: "app"}).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(testRunningTasks(2, serviceWaitTestTime), nil)
	manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{Stack: "app"}).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(testRunningTasks(3, serviceWaitTestTime), nil)

	progress := make([]ServiceProgress, 0)
	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"},
		Progress: func(update ServiceProgress) { progress = append(progress, update) },
	})
	require.NoError(t, err)
	require.Len(t, progress, 2)
	assert.Equal(t, ServicePending, progress[0].State)
	assert.Equal(t, uint64(2), progress[0].Running)
	assert.Equal(t, ServiceReady, progress[1].State)
	assert.Equal(t, uint64(3), progress[1].Running)
}

func TestServiceWaiterReportsVerifiedImageDigest(t *testing.T) {
	confirmed := "sha256:" + strings.Repeat("a", 64)
	older := "sha256:" + strings.Repeat("b", 64)
	for _, tc := range []struct {
		name, image, want string
		replicas          int
	}{
		{name: "matching replicas", image: "api:2@" + confirmed, replicas: 2, want: confirmed},
		{name: "tag only", image: "api:2", replicas: 2},
		{name: "malformed digest", image: "api:2@sha256:abc", replicas: 1},
		{name: "scaled to zero", image: "api:2@" + confirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager := swarm.NewMockServiceManager(gomock.NewController(t))
			service := testReplicatedService("api", "api-id", uint64(tc.replicas), serviceWaitTestTime, tc.image)
			tasks := testRunningTasks(tc.replicas, serviceWaitTestTime, service.ServiceSpec.TaskTemplate)
			oldTask := testTask("old", 1, swarm.TaskStateShutdown, swarm.TaskStateShutdown, serviceWaitTestTime.Add(-time.Hour))
			oldTask.Spec = swarm.NewTaskSpec(dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Image: "api:1@" + older}})
			manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{Stack: "app"}).Return([]swarm.StackService{service}, nil)
			manager.EXPECT().ListTasks(gomock.Any(), service.ID).Return(append(tasks, oldTask), nil)

			result, err := newTestServiceWaiter(manager).Wait(t.Context(), ServiceWaitRequest{StackName: "app", ServiceNames: []string{"api"}})
			require.NoError(t, err)
			assert.Empty(t, result.UnresolvedServices)
			if tc.want == "" {
				assert.Nil(t, result.ImageDigests)
			} else {
				assert.Equal(t, map[string]string{"api": tc.want}, result.ImageDigests)
			}
		})
	}
}

func TestCommonImageDigestRequiresUnanimousSHA256(t *testing.T) {
	a := "api:2@sha256:" + strings.Repeat("a", 64)
	b := "api:2@sha256:" + strings.Repeat("b", 64)
	for _, tc := range []struct {
		name   string
		images []string
	}{
		{name: "different digests", images: []string{a, b}},
		{name: "missing digest", images: []string{a, "api:2"}},
		{name: "non-SHA-256 digest", images: []string{"api:2@sha512:" + strings.Repeat("a", 128)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Empty(t, commonImageDigest(tc.images))
		})
	}
}

func TestServiceWaiterUsesOnlyFinalImageEvidence(t *testing.T) {
	confirmed := "sha256:" + strings.Repeat("a", 64)
	for _, fails := range []bool{false, true} {
		name := "recovers without a digest"
		if fails {
			name = "fails after another service converged"
		}
		t.Run(name, func(t *testing.T) {
			manager := swarm.NewMockServiceManager(gomock.NewController(t))
			api := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2@"+confirmed)
			worker := testReplicatedService("worker", "worker-id", 1, serviceWaitTestTime, "worker:2")
			tagOnly := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
			workerTasks := testRunningTasks(1, serviceWaitTestTime, worker.ServiceSpec.TaskTemplate)
			calls := []any{
				manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api, worker}, nil),
				manager.EXPECT().ListTasks(gomock.Any(), api.ID).Return(testRunningTasks(1, serviceWaitTestTime, api.ServiceSpec.TaskTemplate), nil),
				manager.EXPECT().ListTasks(gomock.Any(), worker.ID).Return(nil, nil),
			}
			if fails {
				worker.UpdateStatus = &swarm.ServiceUpdateStatus{State: swarm.ServiceUpdateStatePaused}
				calls = append(calls,
					manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api, worker}, nil),
					manager.EXPECT().ListTasks(gomock.Any(), api.ID).Return(testRunningTasks(1, serviceWaitTestTime, api.ServiceSpec.TaskTemplate), nil),
					manager.EXPECT().ListTasks(gomock.Any(), worker.ID).Return(nil, nil),
				)
			} else {
				calls = append(calls,
					manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{tagOnly, worker}, nil),
					manager.EXPECT().ListTasks(gomock.Any(), api.ID).Return(nil, nil),
					manager.EXPECT().ListTasks(gomock.Any(), worker.ID).Return(workerTasks, nil),
					manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{tagOnly, worker}, nil),
					manager.EXPECT().ListTasks(gomock.Any(), api.ID).Return(testRunningTasks(1, serviceWaitTestTime, tagOnly.ServiceSpec.TaskTemplate), nil),
					manager.EXPECT().ListTasks(gomock.Any(), worker.ID).Return(workerTasks, nil),
				)
			}
			gomock.InOrder(calls...)
			var apiStates []ServiceState
			result, err := newTestServiceWaiter(manager).Wait(t.Context(), ServiceWaitRequest{
				StackName: "app", ServiceNames: []string{"api", "worker"},
				Progress: func(progress ServiceProgress) {
					if progress.Name == "api" {
						apiStates = append(apiStates, progress.State)
					}
				},
			})
			if fails {
				require.ErrorIs(t, err, ErrConvergenceFailed)
				assert.Equal(t, []ServiceState{ServiceReady}, apiStates)
			} else {
				require.NoError(t, err)
				assert.Equal(t, []ServiceState{ServiceReady, ServicePending, ServiceReady}, apiStates)
			}
			assert.Nil(t, result.ImageDigests)
		})
	}
}

func TestServiceWaiterRollingUpdateIgnoresOldTasks(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	baseline := testReplicatedService("api", "api-id", 3, serviceWaitTestTime.Add(-time.Minute), "api:1")
	service := testReplicatedService("api", "api-id", 3, serviceWaitTestTime, "api:2")
	service.UpdateStatus = &swarm.ServiceUpdateStatus{State: "updating", StartedAt: serviceWaitTestTime}
	oldTasks := testRunningTasks(3, serviceWaitTestTime.Add(-time.Minute))
	firstTasks := append(oldTasks, testTask("new-1", 1, swarm.TaskStateRunning, swarm.TaskStateRunning, serviceWaitTestTime))
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(firstTasks, nil)

	completed := service
	completed.UpdateStatus = &swarm.ServiceUpdateStatus{
		State: "completed", StartedAt: serviceWaitTestTime, CompletedAt: serviceWaitTestTime.Add(time.Second),
	}
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{completed}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(testRunningTasks(3, serviceWaitTestTime), nil)

	progress := make([]ServiceProgress, 0)
	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"}, Baseline: []swarm.StackService{baseline},
		Progress: func(update ServiceProgress) { progress = append(progress, update) },
	})
	require.NoError(t, err)
	require.Len(t, progress, 2)
	assert.Equal(t, uint64(1), progress[0].Running, "old specification tasks must not count")
	assert.Equal(t, ServiceReady, progress[1].State)
}

func TestServiceWaiterWaitsForUpdateStatusCompletion(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	baseline := testReplicatedService("api", "api-id", 1, serviceWaitTestTime.Add(-time.Minute), "api:1")
	service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
	service.UpdateStatus = &swarm.ServiceUpdateStatus{State: "updating", StartedAt: serviceWaitTestTime}
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(testRunningTasks(1, serviceWaitTestTime), nil)
	completed := service
	completed.UpdatedAt = serviceWaitTestTime.Add(2 * time.Second)
	completed.UpdateStatus = &swarm.ServiceUpdateStatus{
		State: "completed", StartedAt: serviceWaitTestTime, CompletedAt: serviceWaitTestTime.Add(time.Second),
	}
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{completed}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(
		testRunningTasks(1, serviceWaitTestTime.Add(500*time.Millisecond)), nil,
	)

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"}, Baseline: []swarm.StackService{baseline},
	})
	require.NoError(t, err)
}

func TestServiceWaiterAllowsFailedTaskReplacement(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
	failed := testTask("failed", 1, swarm.TaskStateShutdown, swarm.TaskStateFailed, serviceWaitTestTime)
	failed.Error = "image pull failed"
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return([]swarm.ServiceTask{failed}, nil)
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(testRunningTasks(1, serviceWaitTestTime.Add(time.Second)), nil)

	progress := make([]ServiceProgress, 0)
	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"},
		Progress: func(update ServiceProgress) { progress = append(progress, update) },
	})
	require.NoError(t, err)
	require.NotEmpty(t, progress)
	assert.Contains(t, progress[0].Message, "image pull failed")
	assert.Equal(t, ServiceReady, progress[len(progress)-1].State)
}

func TestServiceWaiterFailsTerminalUpdateStates(t *testing.T) {
	for _, state := range []string{"paused", "rollback_started", "rollback_paused", "rollback_completed"} {
		t.Run(state, func(t *testing.T) {
			manager := swarm.NewMockServiceManager(gomock.NewController(t))
			service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
			service.UpdateStatus = &swarm.ServiceUpdateStatus{State: swarm.ServiceUpdateState(state), Message: "update failure"}
			manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
			manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(nil, nil)

			err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
				StackName: "app", ServiceNames: []string{"api"},
			})
			require.Error(t, err)
			assert.ErrorContains(t, err, state)
		})
	}
}

func TestServiceWaiterReplicatedServiceScaledToZero(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testReplicatedService("api", "api-id", 0, serviceWaitTestTime, "api:2")
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return([]swarm.ServiceTask{
		testTask("old", 1, swarm.TaskStateShutdown, swarm.TaskStateShutdown, serviceWaitTestTime.Add(-time.Minute)),
	}, nil)

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{StackName: "app", ServiceNames: []string{"api"}})
	require.NoError(t, err)
}

func TestServiceWaiterExistingZeroReplicasAcceptsTaskTemplateUpdateWithoutRollout(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	baseline := testReplicatedService("api", "api-id", 0, serviceWaitTestTime.Add(-time.Minute), "api:1")
	service := testReplicatedService("api", "api-id", 0, serviceWaitTestTime, "api:2")
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(nil, nil)

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"}, Baseline: []swarm.StackService{baseline},
	})
	require.NoError(t, err)
}

func TestServiceWaiterExistingUnchangedZeroReplicasConverges(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testReplicatedService("api", "api-id", 0, serviceWaitTestTime, "api:1")
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(nil, nil)

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"}, Baseline: []swarm.StackService{service},
	})
	require.NoError(t, err)
}

func TestServiceWaiterScaleDownToZeroWaitsForOldTasksToStop(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	baseline := testReplicatedService("api", "api-id", 1, serviceWaitTestTime.Add(-time.Minute), "api:1")
	service := testReplicatedService("api", "api-id", 0, serviceWaitTestTime, "api:1")
	stopping := testTask("old", 1, swarm.TaskStateShutdown, swarm.TaskStateRunning, serviceWaitTestTime.Add(-time.Minute))
	stopped := stopping
	stopped.CurrentState = swarm.TaskStateShutdown
	stopped.UpdatedAt = serviceWaitTestTime.Add(time.Second)
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return([]swarm.ServiceTask{stopping}, nil)
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return([]swarm.ServiceTask{stopped}, nil)

	progress := make([]ServiceProgress, 0)
	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"}, Baseline: []swarm.StackService{baseline},
		Progress: func(update ServiceProgress) { progress = append(progress, update) },
	})
	require.NoError(t, err)
	require.Len(t, progress, 2)
	assert.Equal(t, ServicePending, progress[0].State)
	assert.Contains(t, progress[0].Message, "active tasks to stop")
	assert.Equal(t, ServiceReady, progress[1].State)
}

func TestServiceWaiterScalingConverges(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		before     uint64
		after      uint64
		active     int
		extraTasks []swarm.ServiceTask
	}{
		{name: "scale up", before: 1, after: 3, active: 3},
		{name: "scale down", before: 3, after: 1, active: 1, extraTasks: []swarm.ServiceTask{
			testTask("old-2", 2, swarm.TaskStateShutdown, swarm.TaskStateShutdown, serviceWaitTestTime.Add(-time.Minute)),
			testTask("old-3", 3, swarm.TaskStateShutdown, swarm.TaskStateShutdown, serviceWaitTestTime.Add(-time.Minute)),
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			manager := swarm.NewMockServiceManager(gomock.NewController(t))
			baseline := testReplicatedService("api", "api-id", testCase.before, serviceWaitTestTime.Add(-time.Minute), "api:2")
			service := testReplicatedService("api", "api-id", testCase.after, serviceWaitTestTime, "api:2")
			tasks := append(testRunningTasks(testCase.active, serviceWaitTestTime.Add(-time.Minute)), testCase.extraTasks...)
			manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
			manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(tasks, nil)

			err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
				StackName: "app", ServiceNames: []string{"api"}, Baseline: []swarm.StackService{baseline},
			})
			require.NoError(t, err)
		})
	}
}

func TestServiceWaiterGlobalServiceConverges(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testGlobalService("agent", "agent-id", 2, serviceWaitTestTime)
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "agent-id").Return(testRunningTasks(2, serviceWaitTestTime, service.ServiceSpec.TaskTemplate), nil)

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{StackName: "app", ServiceNames: []string{"agent"}})
	require.NoError(t, err)
}

func TestServiceWaiterNewGlobalServiceWaitsForSchedulerPropagation(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	propagating := testGlobalService("agent", "agent-id", 0, serviceWaitTestTime)
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{propagating}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "agent-id").Return(nil, nil)

	converged := testGlobalService("agent", "agent-id", 2, serviceWaitTestTime)
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{converged}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "agent-id").Return(testRunningTasks(2, serviceWaitTestTime, converged.ServiceSpec.TaskTemplate), nil)

	progress := make([]ServiceProgress, 0)
	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"agent"},
		Progress: func(update ServiceProgress) { progress = append(progress, update) },
	})
	require.NoError(t, err)
	require.Len(t, progress, 2)
	assert.Equal(t, ServicePending, progress[0].State)
	assert.Equal(t, "waiting for global scheduler to create tasks", progress[0].Message)
	assert.Equal(t, ServiceReady, progress[1].State)
}

func TestServiceWaiterGlobalTasksOverrideLaggingServiceStatus(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	propagating := testGlobalService("agent", "agent-id", 0, serviceWaitTestTime)
	pendingTasks := []swarm.ServiceTask{
		testTask("task-1", 0, swarm.TaskStateRunning, swarm.TaskStatePending, serviceWaitTestTime),
		testTask("task-2", 0, swarm.TaskStateRunning, swarm.TaskStatePending, serviceWaitTestTime),
	}
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{propagating}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "agent-id").Return(pendingTasks, nil)

	converged := testGlobalService("agent", "agent-id", 2, serviceWaitTestTime)
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{converged}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "agent-id").Return(testRunningTasks(2, serviceWaitTestTime, converged.ServiceSpec.TaskTemplate), nil)

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"agent"},
	})
	require.NoError(t, err)
}

func TestServiceWaiterExistingGlobalServiceWithZeroEligibleTasksConverges(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	baseline := testGlobalService("agent", "agent-id", 0, serviceWaitTestTime.Add(-time.Minute))
	service := testGlobalService("agent", "agent-id", 0, serviceWaitTestTime)
	service.ServiceSpec.TaskTemplate.ContainerSpec.Image = "agent:2"
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "agent-id").Return(nil, nil)

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"agent"}, Baseline: []swarm.StackService{baseline},
	})
	require.NoError(t, err)
}

func TestServiceWaiterNewGlobalServiceWithZeroDesiredTasksDoesNotConvergePrematurely(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testGlobalService("agent", "agent-id", 0, serviceWaitTestTime)
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil).AnyTimes()
	manager.EXPECT().ListTasks(gomock.Any(), "agent-id").Return(nil, nil).AnyTimes()

	waiter := NewServiceWaiter(manager, nil, time.Millisecond, 4*time.Millisecond)
	err := waitForTest(waiter, t.Context(), ServiceWaitRequest{StackName: "app", ServiceNames: []string{"agent"}})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorContains(t, err, "waiting for global scheduler to create tasks")
}

func TestServiceWaiterUpdatedGlobalServiceDoesNotConvergeBeforeSchedulerPropagation(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	baseline := testGlobalService("agent", "agent-id", 2, serviceWaitTestTime.Add(-time.Minute))
	propagating := testGlobalService("agent", "agent-id", 0, serviceWaitTestTime)
	propagating.ServiceSpec.TaskTemplate.ContainerSpec.Image = "agent:2"
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{propagating}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "agent-id").Return(nil, nil)

	converged := testGlobalService("agent", "agent-id", 2, serviceWaitTestTime)
	converged.ServiceSpec.TaskTemplate.ContainerSpec.Image = "agent:2"
	converged.UpdateStatus = &swarm.ServiceUpdateStatus{
		State: "completed", StartedAt: serviceWaitTestTime, CompletedAt: serviceWaitTestTime.Add(time.Second),
	}
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{converged}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "agent-id").Return(testRunningTasks(2, serviceWaitTestTime, converged.ServiceSpec.TaskTemplate), nil)

	progress := make([]ServiceProgress, 0)
	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"agent"}, Baseline: []swarm.StackService{baseline},
		Progress: func(update ServiceProgress) { progress = append(progress, update) },
	})
	require.NoError(t, err)
	require.Len(t, progress, 2)
	assert.Equal(t, ServicePending, progress[0].State)
	assert.Equal(t, ServiceReady, progress[1].State)
}

func TestServiceWaiterGlobalRollingUpdateConverges(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	baseline := testGlobalService("agent", "agent-id", 2, serviceWaitTestTime.Add(-time.Minute))
	updating := testGlobalService("agent", "agent-id", 2, serviceWaitTestTime)
	updating.ServiceSpec.TaskTemplate.ContainerSpec.Image = "agent:2"
	updating.UpdateStatus = &swarm.ServiceUpdateStatus{State: "updating", StartedAt: serviceWaitTestTime}
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{updating}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "agent-id").Return(testRunningTasks(1, serviceWaitTestTime, updating.ServiceSpec.TaskTemplate), nil)

	completed := updating
	completed.UpdateStatus = &swarm.ServiceUpdateStatus{
		State: "completed", StartedAt: serviceWaitTestTime, CompletedAt: serviceWaitTestTime.Add(time.Second),
	}
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{completed}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "agent-id").Return(testRunningTasks(2, serviceWaitTestTime, completed.ServiceSpec.TaskTemplate), nil)

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"agent"}, Baseline: []swarm.StackService{baseline},
	})
	require.NoError(t, err)
}

func TestServiceWaiterHandlesInitialPropagationDelay(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return(nil, nil)
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(testRunningTasks(1, serviceWaitTestTime), nil)

	progress := make([]ServiceProgress, 0)
	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"},
		Progress: func(update ServiceProgress) { progress = append(progress, update) },
	})
	require.NoError(t, err)
	require.Len(t, progress, 2)
	assert.Equal(t, "waiting for service to appear", progress[0].Message)
	assert.Equal(t, ServiceReady, progress[1].State)
}

func TestServiceWaiterTimeoutIncludesPartialConvergence(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	ready := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
	pending := testReplicatedService("worker", "worker-id", 2, serviceWaitTestTime, "worker:2")
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{ready, pending}, nil).AnyTimes()
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(testRunningTasks(1, serviceWaitTestTime), nil).AnyTimes()
	manager.EXPECT().ListTasks(gomock.Any(), "worker-id").Return(testRunningTasks(1, serviceWaitTestTime, pending.ServiceSpec.TaskTemplate), nil).AnyTimes()

	progress := make([]ServiceProgress, 0)
	waiter := NewServiceWaiter(manager, nil, time.Millisecond, 4*time.Millisecond)
	err := waitForTest(waiter, t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api", "worker"},
		Progress: func(update ServiceProgress) { progress = append(progress, update) },
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorContains(t, err, "worker (1/2 running")
	assert.Equal(t, ServiceFailed, progress[len(progress)-1].State)
}

func TestServiceWaiterPropagatesCancellation(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(nil, nil)
	ctx, cancel := context.WithCancel(t.Context())

	err := waitForTest(newTestServiceWaiter(manager), ctx, ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"},
		Progress: func(ServiceProgress) { cancel() },
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestServiceWaiterSingleServiceIgnoresOtherServices(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	api := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
	worker := testReplicatedService("worker", "worker-id", 2, serviceWaitTestTime, "worker:1")
	worker.RunningTasks = 0
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{api, worker}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(testRunningTasks(1, serviceWaitTestTime), nil)

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"},
	})
	require.NoError(t, err)
}

func TestServiceWaiterReturnsServiceObservationErrors(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return(nil, errors.New("manager unavailable"))

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{StackName: "app", ServiceNames: []string{"api"}})
	require.Error(t, err)
	assert.ErrorContains(t, err, "manager unavailable")
}

func TestServiceWaiterRetriesTemporaryListServicesError(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return(nil, temporaryDockerError())
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(testRunningTasks(1, serviceWaitTestTime), nil)

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"},
	})
	require.NoError(t, err)
}

func TestServiceWaiterRetriesTemporaryListTasksError(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(nil, temporaryDockerError())
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(testRunningTasks(1, serviceWaitTestTime), nil)

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"},
	})
	require.NoError(t, err)
}

func TestServiceWaiterPermanentListTasksErrorIsNotRetried(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	service := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "api:2")
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
	manager.EXPECT().ListTasks(gomock.Any(), "api-id").Return(nil, errors.New("permission denied"))

	err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{
		StackName: "app", ServiceNames: []string{"api"},
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "permission denied")
}

func TestServiceWaiterRepeatedTemporaryErrorsEndInTimeoutWithLatestDiagnostic(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return(nil, temporaryDockerError()).AnyTimes()

	waiter := NewServiceWaiter(manager, nil, time.Millisecond, 4*time.Millisecond)
	err := waitForTest(waiter, t.Context(), ServiceWaitRequest{StackName: "app", ServiceNames: []string{"api"}})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorContains(t, err, "last Docker API error")
	assert.ErrorContains(t, err, "temporary manager connection failure")
}

func TestServiceWaiterContextCancellationDuringTemporaryErrorRetries(t *testing.T) {
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	ctx, cancel := context.WithCancel(t.Context())
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return(nil, temporaryDockerError())
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, swarm.ListServicesFilter) ([]swarm.StackService, error) {
			cancel()
			return nil, temporaryDockerError()
		},
	)

	err := waitForTest(newTestServiceWaiter(manager), ctx, ServiceWaitRequest{StackName: "app", ServiceNames: []string{"api"}})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
}

func temporaryDockerError() error {
	return &net.DNSError{Err: "temporary manager connection failure", IsTemporary: true}
}

func newTestServiceWaiter(manager swarm.ServiceManager) *ServiceWaiter {
	return NewServiceWaiter(manager, nil, time.Millisecond, time.Second)
}

func testReplicatedService(
	name string,
	id string,
	replicas uint64,
	updatedAt time.Time,
	image string,
) swarm.StackService {
	replicasCopy := replicas
	return swarm.StackService{
		ID: id, Name: name, Stack: "app", FullName: "app_" + name, Mode: "replicated", Replicas: &replicasCopy,
		RunningTasks: replicas, DesiredTasks: replicas, CreatedAt: updatedAt, UpdatedAt: updatedAt,
		ServiceSpec: dockerswarm.ServiceSpec{
			Annotations:  dockerswarm.Annotations{Name: "app_" + name},
			TaskTemplate: dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Image: image}},
			Mode:         dockerswarm.ServiceMode{Replicated: &dockerswarm.ReplicatedService{Replicas: &replicasCopy}},
		},
	}
}

func testGlobalService(name, id string, desired uint64, updatedAt time.Time) swarm.StackService {
	return swarm.StackService{
		ID: id, Name: name, Stack: "app", FullName: "app_" + name, Mode: "global",
		RunningTasks: desired, DesiredTasks: desired, CreatedAt: updatedAt, UpdatedAt: updatedAt,
		ServiceSpec: dockerswarm.ServiceSpec{
			Annotations:  dockerswarm.Annotations{Name: "app_" + name},
			TaskTemplate: dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Image: "agent:1"}},
			Mode:         dockerswarm.ServiceMode{Global: &dockerswarm.GlobalService{}},
		},
	}
}

func testRunningTasks(count int, createdAt time.Time, templates ...dockerswarm.TaskSpec) []swarm.ServiceTask {
	tasks := make([]swarm.ServiceTask, 0, count)
	for index := 1; index <= count; index++ {
		tasks = append(tasks, testTask("task-"+time.Duration(index).String(), index,
			swarm.TaskStateRunning, swarm.TaskStateRunning, createdAt))
	}
	if len(templates) > 0 {
		for i := range tasks {
			tasks[i].Spec = swarm.NewTaskSpec(templates[0])
		}
	}
	return tasks
}

func testTask(
	id string,
	slot int,
	desired swarm.TaskState,
	current swarm.TaskState,
	createdAt time.Time,
) swarm.ServiceTask {
	return swarm.ServiceTask{
		ID: id, Slot: slot, DesiredState: desired, CurrentState: current,
		Spec:      swarm.NewTaskSpec(dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Image: "api:2"}}),
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}
}

func TestJobsWaitForCompletion(t *testing.T) {
	for _, mode := range []string{"replicated-job", "global-job"} {
		t.Run(mode, func(t *testing.T) {
			manager := swarm.NewMockServiceManager(gomock.NewController(t))
			manager.EXPECT().ListTasks(gomock.Any(), "job-id").Return(nil, nil).Times(2)
			service := swarm.StackService{ID: "job-id", Name: "job", Mode: mode, DesiredTasks: 1, JobStatus: &dockerswarm.JobStatus{}}
			if mode == "replicated-job" {
				service.ServiceSpec.Mode.ReplicatedJob = &dockerswarm.ReplicatedJob{}
			}
			pending := manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil)
			service.CompletedTasks = 1
			if mode == "global-job" {
				service.DesiredTasks = 0
			}
			manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).After(pending).Return([]swarm.StackService{service}, nil)
			var progress []ServiceProgress
			err := waitForTest(newTestServiceWaiter(manager), t.Context(), ServiceWaitRequest{StackName: "app", ServiceNames: []string{"job"}, Progress: func(p ServiceProgress) { progress = append(progress, p) }})
			require.NoError(t, err)
			require.Len(t, progress, 2)
			assert.Equal(t, ServicePending, progress[0].State)
			assert.Equal(t, ServiceReady, progress[1].State)
		})
	}
}

func TestGlobalJobPartialCompletionIsNotReady(t *testing.T) {
	service := swarm.StackService{ID: "job", Mode: "global-job", DesiredTasks: 1, CompletedTasks: 1, JobStatus: &dockerswarm.JobStatus{}}
	progress := jobProgress(ServiceProgress{State: ServicePending}, swarm.StackService{}, service, nil)
	assert.Equal(t, uint64(2), progress.Desired)
	assert.Equal(t, ServicePending, progress.State)
	service.DesiredTasks = 0
	progress = jobProgress(ServiceProgress{State: ServicePending}, swarm.StackService{}, service, nil)
	assert.Equal(t, ServiceReady, progress.State)
}

// waitForTest keeps error-only scenarios focused on their existing convergence assertions.
func waitForTest(waiter *ServiceWaiter, ctx context.Context, request ServiceWaitRequest) error {
	_, err := waiter.Wait(ctx, request)
	return err
}

func TestServiceWaiterManualRetryOfInitialFailureUsesNewGeneration(t *testing.T) {
	for _, outcome := range []string{"failed", "running"} {
		t.Run(outcome, func(t *testing.T) {
			manager := swarm.NewMockServiceManager(gomock.NewController(t))
			before := testReplicatedService("api", "api-id", 1, serviceWaitTestTime, "busybox:1.36")
			before.ServiceSpec.TaskTemplate.RestartPolicy = &dockerswarm.RestartPolicy{Condition: dockerswarm.RestartPolicyConditionNone}
			// Allocation metadata can be newer than the initial failed task.
			before.UpdatedAt = before.CreatedAt.Add(time.Millisecond)
			exit := 23
			old := testTask("initial-failed", 1, swarm.TaskStateShutdown, swarm.TaskStateFailed, before.CreatedAt)
			old.ExitCode = &exit
			after := before
			after.ServiceSpec.TaskTemplate.ForceUpdate++
			after.UpdatedAt = serviceWaitTestTime.Add(time.Second)
			status := after
			status.UpdateStatus = &swarm.ServiceUpdateStatus{State: "updating", StartedAt: after.UpdatedAt}
			current := testTask("retry-task", 1, swarm.TaskStateRunning, swarm.TaskStateStarting, after.UpdatedAt)
			current.Spec = swarm.NewTaskSpec(after.ServiceSpec.TaskTemplate)
			finished := status
			finished.UpdateStatus = &swarm.ServiceUpdateStatus{State: "completed", StartedAt: after.UpdatedAt}
			if outcome == "failed" {
				current.DesiredState, current.CurrentState = swarm.TaskStateShutdown, swarm.TaskStateFailed
				current.ExitCode = &exit
				finished.UpdateStatus.State = "paused"
				finished.UpdateStatus.Message = "update paused due to failure of task retry-task"
			} else {
				current.CurrentState = swarm.TaskStateRunning
			}
			gomock.InOrder(
				// Stale pre-apply snapshot must not finish the new attempt.
				manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{before}, nil),
				// Accepted ForceUpdate is visible before rolling-update metadata.
				manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{after}, nil),
				manager.EXPECT().ListTasks(gomock.Any(), before.ID).Return([]swarm.ServiceTask{old}, nil),
				manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{status}, nil),
				manager.EXPECT().ListTasks(gomock.Any(), before.ID).Return([]swarm.ServiceTask{old}, nil),
				manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{finished}, nil),
				manager.EXPECT().ListTasks(gomock.Any(), before.ID).Return([]swarm.ServiceTask{old, current}, nil),
			)
			var progress []ServiceProgress
			_, err := newTestServiceWaiter(manager).Wait(t.Context(), ServiceWaitRequest{
				StackName: "app", ServiceNames: []string{"api"}, Baseline: []swarm.StackService{before},
				AppliedServices: []string{"api"}, UnresolvedServices: []string{"api"},
				Progress: func(p ServiceProgress) { progress = append(progress, p) },
			})
			if outcome == "failed" {
				require.ErrorIs(t, err, ErrConvergenceFailed)
				assert.NotErrorIs(t, err, context.DeadlineExceeded)
				assert.ErrorContains(t, err, "id=retry-task state=failed exit_code=23")
			} else {
				require.NoError(t, err)
			}
			require.NotEmpty(t, progress)
			for _, p := range progress[:len(progress)-1] {
				assert.Equal(t, ServicePending, p.State, "old task must not complete the retry")
			}
		})
	}
}
