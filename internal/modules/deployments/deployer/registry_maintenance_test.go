package deployer

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	dockernetwork "github.com/docker/docker/api/types/network"
	dockerregistry "github.com/docker/docker/api/types/registry"
	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/converter"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestRegistryAuthMaintenanceConvertsWithoutRunningDeploymentPipeline(t *testing.T) {
	t.Setenv("DOCKER_AUTH_CONFIG", `{"auths":{"registry.example":{"username":"synthetic","password":"synthetic-token"}}}`)
	ctrl := gomock.NewController(t)
	networks := swarm.NewMockNetworkManager(ctrl)
	configs := swarm.NewMockConfigManager(ctrl)
	secrets := swarm.NewMockSecretManager(ctrl)
	manager := swarm.NewMockServiceManager(ctrl)
	sw := &swarm.Swarm{Networks: networks, Configs: configs, Secrets: secrets, Services: manager}
	desired, err := compose.Parse([]byte(`services:
  api:
    image: registry.example/api:1
    x-init-deploy-jobs:
      - name: migrate
        image: busybox:1.36
        command: ["true"]
`))
	require.NoError(t, err)
	networks.EXPECT().Get(gomock.Any(), "demo_default").Return(swarm.Network{
		ID: "network-id", Name: "demo_default", Scope: "swarm", Driver: "overlay",
	}, nil).Times(2)
	converted, err := converter.New(networks, configs, secrets).Convert(t.Context(), "demo", *desired)
	require.NoError(t, err)
	current := dockerswarm.Service{ID: "api-id", Spec: converted.Services[0]}

	manager.EXPECT().Inspect(gomock.Any(), "demo_api").Return(current, nil)
	manager.EXPECT().Update(gomock.Any(), current.ID, current.Version, gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, _ string, _ dockerswarm.Version, applied dockerswarm.ServiceSpec,
			options dockerswarm.ServiceUpdateOptions,
		) error {
			before, err := json.Marshal(current.Spec)
			require.NoError(t, err)
			after, err := json.Marshal(applied)
			require.NoError(t, err)
			require.JSONEq(t, string(before), string(after))
			require.False(t, options.QueryRegistry)
			deadline, bounded := ctx.Deadline()
			require.True(t, bounded)
			require.WithinDuration(t, time.Now().Add(serviceApplyTimeout), deadline, time.Second)
			return nil
		})
	// All other resource and service operations are strict unexpected calls,
	// including Init Job creation, resource reconciliation and convergence polling.
	native := NewDeployer(time.Millisecond, time.Second, sw, nil, newTestSecretResolver())
	require.NoError(t, native.RefreshRegistryAuth(t.Context(), StackRequest{StackName: "demo", Desired: *desired,
		LiveServices: []swarm.StackService{{ID: current.ID, Name: "api", ServiceSpec: current.Spec}},
	}))
	require.NoError(t, native.RefreshRegistryAuth(t.Context(), StackRequest{StackName: "demo", Desired: *desired,
		LiveServices: []swarm.StackService{{ID: current.ID, Name: "api", ServiceSpec: current.Spec}},
	}),
		"acknowledged service credentials must skip conversion and individual Docker inspection")
}

func TestRegistryAuthMaintenanceRetainsCallerCancellation(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "canceled", true: "deadline exceeded"}[expired], func(t *testing.T) {
			t.Setenv("DOCKER_AUTH_CONFIG", `{"auths":{"registry.example":{"username":"synthetic","password":"synthetic-token"}}}`)
			ctrl := gomock.NewController(t)
			networks := swarm.NewMockNetworkManager(ctrl)
			sw := &swarm.Swarm{Networks: networks, Configs: swarm.NewMockConfigManager(ctrl),
				Secrets: swarm.NewMockSecretManager(ctrl), Services: swarm.NewMockServiceManager(ctrl)}
			ctx, cancel := context.WithCancel(t.Context())
			if expired {
				cancel()
				ctx, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			}
			cancel()
			networks.EXPECT().Get(gomock.Any(), "demo_default").DoAndReturn(
				func(actual context.Context, _ string, _ ...dockernetwork.InspectOptions) (swarm.Network, error) {
					if expected, exists := ctx.Deadline(); exists {
						deadline, bounded := actual.Deadline()
						require.True(t, bounded)
						require.Equal(t, expected, deadline, "maintenance must not extend an earlier caller deadline")
					}
					return swarm.Network{}, actual.Err()
				})
			native := NewDeployer(time.Millisecond, time.Second, sw, nil, newTestSecretResolver())
			err := native.RefreshRegistryAuth(ctx, StackRequest{StackName: "demo", Desired: compose.Compose{
				Services: compose.Services{{Name: "api", Image: "registry.example/api:1"}},
			}})
			require.ErrorIs(t, err, ctx.Err(), "safe converter diagnostics must preserve cancellation classification")
		})
	}
}

func TestRegistryAuthMaintenanceRetainsPartialProgress(t *testing.T) {
	for _, next := range []string{"retry", "rollback", "remove"} {
		t.Run(next, func(t *testing.T) {
			t.Setenv("DOCKER_AUTH_CONFIG", "")
			dir := t.TempDir()
			t.Setenv("DOCKER_CONFIG", dir)
			writeMaintenanceAuth(t, dir, "A")
			native, request, manager, live := registryMaintenanceFixture(t, `services:
  a:
    image: registry.example/a:1
  b:
    image: registry.example/b:1
`)
			if next != "remove" {
				expectMaintenanceAuth(t, manager, live["a"], "A", nil)
				expectMaintenanceAuth(t, manager, live["b"], "A", nil)
				require.NoError(t, refreshMaintenance(t, native, request, live))
				writeMaintenanceAuth(t, dir, "B")
			}
			token := "B"
			if next == "remove" {
				token = "A"
			}
			expectMaintenanceAuth(t, manager, live["a"], token, nil)
			expectMaintenanceAuth(t, manager, live["b"], token, errors.New("synthetic update failure"))
			require.Error(t, refreshMaintenance(t, native, request, live))

			switch next {
			case "retry":
				expectMaintenanceAuth(t, manager, live["b"], "B", nil)
			case "rollback":
				writeMaintenanceAuth(t, dir, "A")
				expectMaintenanceAuth(t, manager, live["a"], "A", nil)
			case "remove":
				require.NoError(t, os.Remove(filepath.Join(dir, "config.json")))
				expectMaintenanceAuth(t, manager, live["a"], "", nil)
			}
			require.NoError(t, refreshMaintenance(t, native, request, live))
			// No further Inspect or Update calls are expected for either service.
			require.NoError(t, refreshMaintenance(t, native, request, live))
		})
	}
}

func TestRegistryAuthMaintenanceRechecksDeferredServices(t *testing.T) {
	for _, reason := range []string{"external execution", "pause sync", "updating", "missing", "drift"} {
		t.Run(reason, func(t *testing.T) {
			t.Setenv("DOCKER_AUTH_CONFIG", `{"auths":{"registry.example":{"username":"synthetic","password":"A"}}}`)
			native, request, manager, live := registryMaintenanceFixture(t, `services:
  api:
    image: registry.example/api:1
    deploy:
      replicas: 1
      labels:
        org.swarm-deploy.service.sync.policy.replicasManaged: "false"
`)
			current := live["api"]
			switch reason {
			case "external execution":
				policy := &dockerswarm.RestartPolicy{Condition: dockerswarm.RestartPolicyConditionNone}
				current.Spec.TaskTemplate.RestartPolicy = policy
				request.Desired.Services[0].Deploy.RestartPolicy = &compose.ServiceDeployRestartPolicy{Condition: "none"}
				live["api"] = current
			case "pause sync":
				request.PreservedServices = []string{"api"}
			case "updating":
				busy := current
				busy.UpdateStatus = &dockerswarm.UpdateStatus{State: dockerswarm.UpdateStateUpdating}
				live["api"] = busy
			case "missing":
				delete(live, "api")
				manager.EXPECT().Inspect(gomock.Any(), current.Spec.Name).Return(dockerswarm.Service{}, swarm.ErrServiceNotFound)
			case "drift":
				drifted := current
				drifted.Spec.TaskTemplate.ContainerSpec = &dockerswarm.ContainerSpec{Image: "registry.example/other:1"}
				live["api"] = drifted
				manager.EXPECT().Inspect(gomock.Any(), current.Spec.Name).Return(drifted, nil)
			}
			require.NoError(t, refreshMaintenance(t, native, request, live))

			if reason == "external execution" {
				current.Spec.Mode.Replicated.Replicas = new(uint64)
			}
			live["api"] = current
			request.PreservedServices = nil
			expectMaintenanceAuth(t, manager, current, "A", nil)
			require.NoError(t, refreshMaintenance(t, native, request, live))
			require.NoError(t, refreshMaintenance(t, native, request, live))
		})
	}
}

func TestRegistryAuthMaintenanceRefreshesRecreatedService(t *testing.T) {
	t.Setenv("DOCKER_AUTH_CONFIG", `{"auths":{"registry.example":{"username":"synthetic","password":"A"}}}`)
	native, request, manager, live := registryMaintenanceFixture(t, `services:
  api:
    image: registry.example/api:1
`)
	for _, id := range []string{"original-id", "replacement-id"} {
		current := live["api"]
		current.ID = id
		live["api"] = current
		expectMaintenanceAuth(t, manager, current, "A", nil)
		require.NoError(t, refreshMaintenance(t, native, request, live))
		require.NoError(t, refreshMaintenance(t, native, request, live))
	}
}

func registryMaintenanceFixture(t *testing.T, source string) (
	StackDeployer, StackRequest, *swarm.MockServiceManager, map[string]dockerswarm.Service,
) {
	t.Helper()
	ctrl := gomock.NewController(t)
	networks := swarm.NewMockNetworkManager(ctrl)
	configs := swarm.NewMockConfigManager(ctrl)
	secrets := swarm.NewMockSecretManager(ctrl)
	manager := swarm.NewMockServiceManager(ctrl)
	sw := &swarm.Swarm{Networks: networks, Configs: configs, Secrets: secrets, Services: manager}
	desired, err := compose.Parse([]byte(source))
	require.NoError(t, err)
	networks.EXPECT().Get(gomock.Any(), "demo_default").Return(swarm.Network{
		ID: "network-id", Name: "demo_default", Scope: "swarm", Driver: "overlay",
	}, nil).AnyTimes()
	converted, err := converter.New(networks, configs, secrets).Convert(t.Context(), "demo", *desired)
	require.NoError(t, err)
	live := make(map[string]dockerswarm.Service)
	for _, spec := range converted.Services {
		live[spec.Name[len("demo_"):]] = dockerswarm.Service{ID: spec.Name + "-id", Spec: spec}
	}
	return NewDeployer(time.Millisecond, time.Second, sw, nil, newTestSecretResolver()),
		StackRequest{StackName: "demo", Desired: *desired}, manager, live
}

func expectMaintenanceAuth(t *testing.T, manager *swarm.MockServiceManager, current dockerswarm.Service, token string, updateErr error) {
	t.Helper()
	inspect := manager.EXPECT().Inspect(gomock.Any(), current.Spec.Name).Return(current, nil)
	manager.EXPECT().Update(gomock.Any(), current.ID, current.Version, gomock.Any(), gomock.Any()).After(inspect).DoAndReturn(
		func(_ context.Context, _ string, _ dockerswarm.Version, applied dockerswarm.ServiceSpec, options dockerswarm.ServiceUpdateOptions) error {
			before, err := json.Marshal(current.Spec)
			require.NoError(t, err)
			after, err := json.Marshal(applied)
			require.NoError(t, err)
			require.JSONEq(t, string(before), string(after))
			require.NotEmpty(t, options.EncodedRegistryAuth, "credential removal must explicitly replace old auth")
			auth, err := dockerregistry.DecodeAuthConfig(options.EncodedRegistryAuth)
			require.NoError(t, err)
			assert.Equal(t, token, auth.Password)
			assert.False(t, options.QueryRegistry)
			return updateErr
		})
}

func writeMaintenanceAuth(t *testing.T, dir, token string) {
	t.Helper()
	replacement := filepath.Join(dir, "replacement.json")
	require.NoError(t, os.WriteFile(replacement,
		[]byte(`{"auths":{"registry.example":{"username":"synthetic","password":"`+token+`"}}}`), 0o600))
	require.NoError(t, os.Rename(replacement, filepath.Join(dir, "config.json")))
}

func refreshMaintenance(t *testing.T, native StackDeployer, request StackRequest, live map[string]dockerswarm.Service) error {
	t.Helper()
	request.LiveServices = nil
	for name, current := range live {
		service := swarm.StackService{ID: current.ID, Name: name, ServiceSpec: current.Spec}
		if current.UpdateStatus != nil {
			service.UpdateStatus = &swarm.ServiceUpdateStatus{State: current.UpdateStatus.State}
		}
		request.LiveServices = append(request.LiveServices, service)
	}
	return native.RefreshRegistryAuth(t.Context(), request)
}
