package controller

import (
	"fmt"
	"testing"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/converter"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/waiter"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/pruner"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestAutomaticRetryReportsTerminalSwarmFailure(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state dockerswarm.UpdateState
	}{
		{name: "previously healthy service stops during backoff"},
		{name: "Swarm rolls back accepted update during backoff", state: dockerswarm.UpdateStateRollbackCompleted},
		{name: "private image update paused during backoff", state: dockerswarm.UpdateStatePaused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DOCKER_AUTH_CONFIG", `{"auths":{}}`)
			now := time.Now().UTC()
			db, lifecycle, bus := openService(t, WithClock(func() time.Time { return now }))
			ctrl := gomock.NewController(t)
			manager := swarm.NewMockServiceManager(ctrl)
			networks := swarm.NewMockNetworkManager(ctrl)
			configs := swarm.NewMockConfigManager(ctrl)
			secrets := swarm.NewMockSecretManager(ctrl)
			networks.EXPECT().Get(gomock.Any(), "app_default").Return(swarm.Network{
				ID: "network", Name: "app_default", Scope: "swarm", Driver: "overlay",
				Labels: map[string]string{labelsdict.StackNamespace: "app"},
			}, nil).AnyTimes()
			configs.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
			secrets.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()

			desired := desiredServices("api", "worker")
			switch tc.state {
			case dockerswarm.UpdateStatePaused:
				t.Setenv("DOCKER_AUTH_CONFIG", `{"auths":{"registry.example":{"username":"robot","password":"synthetic-token"}}}`)
				desired.Compose.Services[1].Image = "registry.example/worker:1"
				desired.Compose.Services[1].Deploy.UpdateConfig = &compose.ServiceDeployUpdateConfig{FailureAction: "pause"}
			case dockerswarm.UpdateStateRollbackCompleted:
				desired.Compose.Services[1].Deploy.UpdateConfig = &compose.ServiceDeployUpdateConfig{FailureAction: "rollback"}
			default:
				desired.Compose.Services[1].Deploy.RestartPolicy = &compose.ServiceDeployRestartPolicy{Condition: "none"}
			}
			names := desired.Compose.Services.Names()
			first, err := lifecycle.StartIfChanged(t.Context(), "app", "one", desired, true, StartOptions{TargetServices: names})
			require.NoError(t, err)
			unresolved := []string{"api"}
			if tc.state != "" {
				generation := deploymentmodel.UpdateGeneration{
					ServiceID: "worker-id", After: now.Add(-time.Hour), Mode: deploymentmodel.VerifyNewGeneration,
				}
				_, err = lifecycle.RecordUpdateGeneration(t.Context(), first.ID, "worker", generation)
				require.NoError(t, err)
				unresolved = append(unresolved, "worker")
			}
			created := now.Add(time.Second)
			now = now.Add(31 * time.Second)
			require.NoError(t, lifecycle.Complete(t.Context(), first.ID, Completion{
				Outcome: CompletionConvergenceFailed, Retryable: true,
				Diagnostic:   fmt.Errorf("%w: %w", waiter.ErrConvergenceFailed, waiter.ErrRepeatedTaskFailures),
				Verification: deploymentmodel.Verification{Known: true, UnresolvedServices: unresolved},
			}))
			now = now.Add(automaticRetryDelay)
			converted, err := converter.New(networks, configs, secrets).Convert(t.Context(), "app", desired.Compose)
			require.NoError(t, err)
			sw := &swarm.Swarm{Services: manager, Networks: networks, Configs: configs, Secrets: secrets}
			native := deployer.NewDeployer(time.Millisecond, 100*time.Millisecond, sw, nil, deployer.NewSecretResolver(deployer.PlaintextDecoder{}))
			c := NewController(NewService(db, bus, WithClock(func() time.Time { return now })), native, manager, pruner.NewServicePruner(manager, bus, false), &metrics.NopDeploys{})
			one := uint64(1)
			var live []swarm.StackService
			for i, spec := range converted.Services {
				name := names[i]
				svc := swarm.StackService{
					ID: name + "-id", Name: name, FullName: spec.Name, Stack: "app", Mode: "replicated", Replicas: &one,
					DesiredTasks: 1, RunningTasks: 1, CreatedAt: created, UpdatedAt: created, ServiceSpec: spec,
				}
				inspect := dockerswarm.Service{ID: svc.ID, Spec: spec, Meta: dockerswarm.Meta{CreatedAt: created, UpdatedAt: created}}
				task := swarm.ServiceTask{
					ID: name + "-task", Slot: 1, DesiredState: swarm.TaskStateRunning, CurrentState: swarm.TaskStateRunning,
					Spec: swarm.NewTaskSpec(spec.TaskTemplate), CreatedAt: created, UpdatedAt: created,
				}
				if name == "worker" {
					if tc.state == dockerswarm.UpdateStateRollbackCompleted {
						restored := *spec.TaskTemplate.ContainerSpec
						restored.Image = "example/worker:0"
						svc.ServiceSpec.TaskTemplate.ContainerSpec = &restored
						svc.ServiceSpec.Labels = map[string]string{labelsdict.StackNamespace: "app", "com.docker.stack.image": restored.Image}
						task.Spec = swarm.NewTaskSpec(svc.ServiceSpec.TaskTemplate)
					} else {
						exit := 1
						task.DesiredState = swarm.TaskStateShutdown
						task.CurrentState = swarm.TaskStateFailed
						task.ExitCode = &exit
						task.UpdatedAt = now.Add(-time.Second)
						svc.RunningTasks = 0
					}
					if tc.state != "" {
						svc.CreatedAt = created.Add(-time.Hour * 2)
						svc.UpdatedAt = now.Add(-time.Second)
						svc.UpdateStatus = &swarm.ServiceUpdateStatus{State: tc.state, StartedAt: created}
						inspect.Spec = svc.ServiceSpec
						inspect.Meta = dockerswarm.Meta{CreatedAt: svc.CreatedAt, UpdatedAt: svc.UpdatedAt}
						inspect.UpdateStatus = &dockerswarm.UpdateStatus{State: tc.state, StartedAt: &created}
					}
				}
				manager.EXPECT().Inspect(gomock.Any(), spec.Name).Return(inspect, nil).AnyTimes()
				live = append(live, svc)
				calls := manager.EXPECT().ListTasks(gomock.Any(), svc.ID).Return([]swarm.ServiceTask{task}, nil)
				if name == "worker" {
					calls.MinTimes(1)
				} else {
					calls.AnyTimes()
				}
			}
			// Any Update call fails this test. Automatic retries must inspect the accepted generation.
			manager.EXPECT().TaskLogs(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil, fmt.Errorf("no logs")).AnyTimes()
			manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return(live, nil).AnyTimes()
			result, err := c.Execute(t.Context(), ExecuteRequest{Stack: config.StackSpec{Name: "app"}, Commit: "one", Desired: desired, TargetServices: names})
			require.NotNil(t, result.Attempt)
			store := deploymentstore.NewStore(db)
			_, baseErr := store.BaselineDeploymentID(t.Context(), "app")
			stored, readErr := store.Get(t.Context(), first.DeploymentID)
			require.NoError(t, readErr)
			require.ErrorIs(t, err, waiter.ErrConvergenceFailed)
			require.Equal(t, 2, result.Attempt.Number)
			require.Equal(t, first.DeploymentID, result.Attempt.DeploymentID)
			require.ElementsMatch(t, names, result.Attempt.TargetServices)
			require.Empty(t, result.AppliedRevisions)
			require.ErrorIs(t, baseErr, deploymentstore.ErrNotFound)
			require.Equal(t, deploymentmodel.Failed, stored.Status)
			require.False(t, stored.Retryable)
			require.Equal(t, []string{"worker"}, stored.Verification.UnresolvedServices)
		})
	}
}
