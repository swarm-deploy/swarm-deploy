package waiter

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/services"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestGlobalStartupBudgetSurvivesRestartDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ctrl := gomock.NewController(t)
		manager := swarm.NewMockServiceManager(ctrl)
		nodes := swarm.NewMockNodeManager(ctrl)
		before := testGlobalService("agent", "gid", 1, start.Add(-time.Hour))
		after := testGlobalService("agent", "gid", 0, start)
		after.CreatedAt = before.CreatedAt
		after.ServiceSpec.TaskTemplate.ContainerSpec.Image = "agent:2"
		after.UpdateStatus = &swarm.ServiceUpdateStatus{State: swarm.ServiceUpdateStateUpdating, StartedAt: start}
		replacementStarting := func() bool { return (time.Since(start)/(5*time.Second))%2 == 1 }
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, swarm.ListServicesFilter) ([]swarm.StackService, error) {
			s := after
			if replacementStarting() {
				s.DesiredTasks = 1
			}
			return []swarm.StackService{s}, nil
		}).AnyTimes()
		nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{{ID: "restart", Availability: "active", Status: "ready"}}, nil).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), after.ID).DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			rejection := time.Since(start).Truncate(10 * time.Second)
			failed := testGlobalStartupTask(after, rejection.String(), "restart", swarm.TaskStateShutdown, swarm.TaskStateRejected, start.Add(rejection))
			failed.Error = "No such image: agent:2"
			replacement := testGlobalStartupTask(after, "next-"+rejection.String(), "restart", swarm.TaskStateReady, swarm.TaskStateNew, failed.CreatedAt.Add(time.Nanosecond))
			if replacementStarting() {
				replacement.DesiredState = swarm.TaskStateRunning
				replacement.CurrentState = swarm.TaskStatePreparing
			}
			return []swarm.ServiceTask{failed, replacement}, nil
		}).AnyTimes()
		_, err := NewServiceWaiter(manager, nodes, 5*time.Second, time.Minute).Wait(t.Context(), ServiceWaitRequest{
			StackName: "app", ServiceNames: []string{"agent"}, Baseline: []swarm.StackService{before},
			AppliedServices: []string{"agent"},
		})
		require.ErrorIs(t, err, ErrRepeatedTaskFailures)
		require.Equal(t, 30*time.Second, time.Since(start))
	})
}

func TestGlobalServiceWaitsForStoppingTask(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		manager := swarm.NewMockServiceManager(gomock.NewController(t))
		baseline := testGlobalService("agent", "gid", 0, start.Add(-time.Hour))
		service := baseline
		service.UpdatedAt = start
		service.ServiceSpec.Labels = map[string]string{"version": "1"}
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return([]swarm.StackService{service}, nil).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), "gid").DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			if time.Since(start) >= 5*time.Second {
				return nil, nil
			}
			return []swarm.ServiceTask{testGlobalStartupTask(service, "stopping", "n", swarm.TaskStateShutdown, swarm.TaskStateRunning, start.Add(-time.Second))}, nil
		}).AnyTimes()
		_, err := NewServiceWaiter(manager, nil, time.Second, time.Minute).Wait(t.Context(), ServiceWaitRequest{
			StackName: "app", ServiceNames: []string{"agent"}, Baseline: []swarm.StackService{baseline},
			AppliedServices: []string{"agent"}, ExpectedSpecs: map[string]dockerswarm.ServiceSpec{"agent": service.ServiceSpec},
		})
		require.NoError(t, err)
		require.Equal(t, 5*time.Second, time.Since(start))
	})
}

func TestGlobalEndpointUpdateIgnoresEarlierFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		before := testGlobalService("agent", "gid", 0, start.Add(-time.Hour))
		before.ServiceSpec.TaskTemplate.RestartPolicy = &dockerswarm.RestartPolicy{Condition: dockerswarm.RestartPolicyConditionNone}
		after := before
		after.UpdatedAt = start
		after.ServiceSpec.EndpointSpec = &dockerswarm.EndpointSpec{Ports: []dockerswarm.PortConfig{{TargetPort: 80, PublishedPort: 8081}}}
		after.UpdateStatus = &swarm.ServiceUpdateStatus{State: swarm.ServiceUpdateStateUpdating, StartedAt: start}
		earlierFailure := testGlobalStartupTask(after, "old", "node", swarm.TaskStateShutdown, swarm.TaskStateRejected, start.Add(-time.Minute))
		earlierFailure.NodeInfo = &swarm.Node{ID: "node", Availability: "active", Status: "ready"}
		earlierFailure.NodeInfoKnown = true
		manager := swarm.NewMockServiceManager(gomock.NewController(t))
		manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, swarm.ListServicesFilter) ([]swarm.StackService, error) {
			svc := after
			if time.Since(start) > 0 {
				svc.DesiredTasks = 1
				svc.RunningTasks = 1
				svc.UpdateStatus = &swarm.ServiceUpdateStatus{State: swarm.ServiceUpdateStateCompleted, StartedAt: start}
			}
			return []swarm.StackService{svc}, nil
		}).AnyTimes()
		manager.EXPECT().ListTasks(gomock.Any(), "gid").DoAndReturn(func(context.Context, string) ([]swarm.ServiceTask, error) {
			if time.Since(start) > 0 {
				return []swarm.ServiceTask{earlierFailure, testGlobalStartupTask(after, "new", "node", swarm.TaskStateRunning, swarm.TaskStateRunning, start.Add(time.Millisecond))}, nil
			}
			return []swarm.ServiceTask{earlierFailure}, nil
		}).AnyTimes()
		manager.EXPECT().TaskLogs(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil, context.Canceled).AnyTimes()
		_, err := NewServiceWaiter(manager, nil, time.Second, time.Minute).Wait(t.Context(), ServiceWaitRequest{
			StackName: "app", ServiceNames: []string{"agent"}, Baseline: []swarm.StackService{before},
			AppliedServices: []string{"agent"}, ExpectedSpecs: map[string]dockerswarm.ServiceSpec{"agent": after.ServiceSpec},
			UpdateGenerations: map[string]services.UpdateGeneration{
				"agent": {ServiceID: after.ID, After: before.UpdatedAt, Mode: services.VerifyNewGeneration},
			},
		})
		require.NoError(t, err)
		require.Equal(t, time.Second, time.Since(start))
	})
}
