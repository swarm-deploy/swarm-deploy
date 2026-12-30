package deployer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestDeployStackReconcilesResourcesBeforeInitJobs(t *testing.T) {
	tests := []struct {
		name string

		resourceID    string
		resourceName  string
		fileName      string
		fileContent   string
		configs       compose.Configs
		secrets       compose.Secrets
		serviceConfig []compose.ObjectRef
		serviceSecret []compose.ObjectRef
		resolved      func(InitJobSpec) ResolvedResource
	}{
		{
			name: "config",

			resourceID:   "config-id",
			resourceName: "demo_app-config",
			fileName:     "config.yaml",
			fileContent:  "log_level: info",
			configs: compose.Configs{
				"app-config": {Alias: "app-config", File: "config.yaml", Data: []byte("log_level: info")},
			},
			serviceConfig: []compose.ObjectRef{{Source: "app-config", Target: "/etc/app/config.yaml"}},
			resolved: func(spec InitJobSpec) ResolvedResource {
				return spec.ResolvedConfigs["app-config"]
			},
		},
		{
			name: "secret",

			resourceID:   "secret-id",
			resourceName: "demo_db-password",
			fileName:     "password.txt",
			fileContent:  "secret-value",
			secrets: compose.Secrets{
				"db-password": {Alias: "db-password", File: "password.txt", Data: []byte("secret-value")},
			},
			serviceSecret: []compose.ObjectRef{{Source: "db-password"}},
			resolved: func(spec InitJobSpec) ResolvedResource {
				return spec.ResolvedSecrets["db-password"]
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, tt.fileName), []byte(tt.fileContent), 0o600), "write resource")

			events := make([]string, 0, 3)
			createdName := ""
			var createdData []byte
			ctrl := gomock.NewController(t)
			configs := swarm.NewMockConfigManager(ctrl)
			secrets := swarm.NewMockSecretManager(ctrl)
			managers := &swarm.Swarm{Configs: configs, Secrets: secrets}

			if tt.name == "config" {
				configs.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil)
				configs.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req swarm.CreateConfigRequest) (string, error) {
					events = append(events, "config-create")
					createdName, createdData = req.Name, bytes.Clone(req.Data)
					return tt.resourceID, nil
				})
			} else {
				secrets.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil)
				secrets.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req swarm.CreateSecretRequest) (string, error) {
					events = append(events, "secret-create")
					createdName, createdData = req.Name, bytes.Clone(req.Data)
					return tt.resourceID, nil
				})
			}
			initJobs := &fakeInitJobExecutor{events: &events}

			deployer := &Deployer{secretResolver: newTestSecretResolver(),
				resources:     newResourceReconciler(managers),
				initJobRunner: initJobs,
				serviceWaiter: newSuccessfulServiceWaiter(t),
			}
			wireNativeTestDeployer(t, deployer)

			desired := compose.Compose{
				Configs: tt.configs,
				Secrets: tt.secrets,
				Services: []compose.Service{{
					Name:     "api",
					Image:    "alpine:3",
					Configs:  tt.serviceConfig,
					Secrets:  tt.serviceSecret,
					InitJobs: []compose.InitJob{{Name: "migrate", Image: "example/migrate:latest"}},
				}},
			}

			_, err := deployer.DeployStack(context.Background(), StackRequest{
				StackName:         "demo",
				SourceComposePath: filepath.Join(dir, "compose.yaml"),
				Desired:           desired, TargetServices: desired.Services.Names(),
			})
			require.NoError(t, err, "deploy stack")

			assert.Equal(t, tt.resourceName, createdName)
			assert.Equal(t, []byte(tt.fileContent), createdData)
			require.Len(t, initJobs.calls, 1, "expected one init job")
			assert.Equal(t, ResolvedResource{ID: tt.resourceID, Name: tt.resourceName}, tt.resolved(initJobs.calls[0]))
			assert.Equal(t, []string{tt.name + "-create", "init:api:migrate"}, events, "resource must exist before init job")
		})
	}
}

func TestResourceReconcilerReusesExistingResource(t *testing.T) {
	configs := swarm.NewMockConfigManager(gomock.NewController(t))
	managers := &swarm.Swarm{Configs: configs}
	configs.EXPECT().List(gomock.Any(), gomock.Any()).Return([]swarm.Config{{ID: "existing-id", Name: "demo_app-config"}}, nil)
	resolved, err := newResourceReconciler(managers).Reconcile(
		context.Background(),
		"demo",
		compose.Configs{"app-config": {Alias: "app-config", File: "unused.yaml"}},
		nil,
		nil,
	)
	require.NoError(t, err, "reconcile resources")

	assert.Equal(t, ResolvedResource{ID: "existing-id", Name: "demo_app-config"}, resolved.configs["app-config"])
}

func TestResourceReconcilerUsesRotatedNameOnce(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("v2"), 0o600), "write config")

	const rotatedName = "demo-app-config-abc123"
	configs := swarm.NewMockConfigManager(gomock.NewController(t))
	managers := &swarm.Swarm{Configs: configs}
	gomock.InOrder(
		configs.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil),
		configs.EXPECT().Create(gomock.Any(), gomock.Any()).Return("rotated-id", nil),
		configs.EXPECT().List(gomock.Any(), gomock.Any()).Return([]swarm.Config{{ID: "rotated-id", Name: rotatedName}}, nil),
	)
	reconciler := newResourceReconciler(managers)
	objects := compose.Configs{
		"app-config": {Alias: "app-config", Name: rotatedName, File: "config.yaml", Data: []byte("v2")},
	}

	first, err := reconciler.Reconcile(context.Background(), "demo", objects, nil, nil)
	require.NoError(t, err, "first reconcile")
	second, err := reconciler.Reconcile(context.Background(), "demo", objects, nil, nil)
	require.NoError(t, err, "second reconcile")

	assert.Equal(t, ResolvedResource{ID: "rotated-id", Name: rotatedName}, first.configs["app-config"])
	assert.Equal(t, first.configs["app-config"], second.configs["app-config"], "all consumers must reuse one rotated resource")
}

func TestDeployStackInitJobFailureDoesNotDeleteResources(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("new"), 0o600), "write config")

	configs := swarm.NewMockConfigManager(gomock.NewController(t))
	managers := &swarm.Swarm{Configs: configs}
	configs.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil)
	configs.EXPECT().Create(gomock.Any(), gomock.Any()).Return("new-id", nil)
	// No Remove expectation. Failed Init Jobs must leave existing resources intact.
	initErr := errors.New("migration failed")
	initJobs := &fakeInitJobExecutor{errAt: 1, err: initErr}

	deployer := &Deployer{secretResolver: newTestSecretResolver(),
		resources:     newResourceReconciler(managers),
		initJobRunner: initJobs,
		serviceWaiter: newSuccessfulServiceWaiter(t),
	}
	serviceManager := swarm.NewMockServiceManager(gomock.NewController(t))
	wireNativeTestDeployerWithServiceManager(t, deployer, serviceManager, false)
	desired := compose.Compose{
		Configs: compose.Configs{
			"app-config": {Alias: "app-config", Name: "demo-app-config-new", File: "config.yaml", Data: []byte("new")},
		},
		Services: []compose.Service{{
			Name:     "api",
			Image:    "alpine:3",
			Configs:  []compose.ObjectRef{{Source: "app-config"}},
			InitJobs: []compose.InitJob{{Name: "migrate", Image: "example/migrate:latest"}},
		}},
	}

	_, err := deployer.DeployStack(context.Background(), StackRequest{
		StackName:         "demo",
		SourceComposePath: filepath.Join(dir, "compose.yaml"),
		Desired:           desired, TargetServices: desired.Services.Names(),
	})
	require.ErrorIs(t, err, initErr, "init job failure must be preserved")

}

func TestResourceReconcilerListsMultipleResourcesInBulk(t *testing.T) {
	ctrl := gomock.NewController(t)
	configs := swarm.NewMockConfigManager(ctrl)
	secrets := swarm.NewMockSecretManager(ctrl)
	managers := &swarm.Swarm{Configs: configs, Secrets: secrets}
	configs.EXPECT().List(gomock.Any(), gomock.Any()).Return([]swarm.Config{{ID: "config-a-id", Name: "demo_config-a"}, {ID: "config-b-id", Name: "demo_config-b"}}, nil)
	secrets.EXPECT().List(gomock.Any(), gomock.Any()).Return([]swarm.Secret{
		{ID: "secret-a-id", Name: "demo_secret-a", Labels: map[string]string{"com.docker.stack.namespace": "demo"}},
		{ID: "secret-b-id", Name: "demo_secret-b", Labels: map[string]string{"com.docker.stack.namespace": "demo"}},
	}, nil)
	resolved, err := newResourceReconciler(managers).Reconcile(
		context.Background(),
		"demo",
		compose.Configs{
			"config-b": {Alias: "config-b", File: "unused-b"},
			"config-a": {Alias: "config-a", File: "unused-a"},
		},
		compose.Secrets{
			"secret-b": {Alias: "secret-b", File: "unused-b"},
			"secret-a": {Alias: "secret-a", File: "unused-a"},
		},
		nil,
	)
	require.NoError(t, err, "reconcile resources")

	assert.Equal(t, "config-a-id", resolved.configs["config-a"].ID)
	assert.Equal(t, "config-b-id", resolved.configs["config-b"].ID)
	assert.Equal(t, "secret-a-id", resolved.secrets["secret-a"].ID)
	assert.Equal(t, "secret-b-id", resolved.secrets["secret-b"].ID)
}

func TestResourceReconcilerPreservesComposeResourceOptions(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.txt"), []byte("config-data"), 0o600), "write config")

	ctrl := gomock.NewController(t)
	configs := swarm.NewMockConfigManager(ctrl)
	secrets := swarm.NewMockSecretManager(ctrl)
	managers := &swarm.Swarm{Configs: configs, Secrets: secrets}

	var createdConfig swarm.CreateConfigRequest
	var createdSecret swarm.CreateSecretRequest
	configs.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil)
	secrets.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil)
	configs.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req swarm.CreateConfigRequest) (string, error) {
		createdConfig = req
		return "config-id", nil
	})
	secrets.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req swarm.CreateSecretRequest) (string, error) {
		createdSecret = req
		return "secret-id", nil
	})
	_, err := newResourceReconciler(managers).Reconcile(
		context.Background(),
		"demo",
		compose.Configs{
			"app-config": {
				Alias:          "app-config",
				File:           "config.txt",
				Data:           []byte("config-data"),
				Labels:         *compose.NewLabels(map[string]string{"purpose": "init"}),
				TemplateDriver: "golang",
			},
		},
		compose.Secrets{
			"app-secret": {
				Alias:          "app-secret",
				Driver:         "vault",
				DriverOpts:     map[string]string{"key": "apps/demo"},
				Labels:         *compose.NewLabels(map[string]string{"sensitivity": "high"}),
				TemplateDriver: "golang",
			},
		},
		nil,
	)
	require.NoError(t, err, "reconcile resources")

	assert.Equal(t, "demo_app-config", createdConfig.Name)
	assert.Equal(t, []byte("config-data"), createdConfig.Data)
	assert.Equal(t, map[string]string{"purpose": "init", "com.docker.stack.namespace": "demo"}, createdConfig.Labels)

	assert.Equal(t, "golang", createdConfig.TemplateDriver)

	assert.Equal(t, "demo_app-secret", createdSecret.Name)
	assert.Empty(t, createdSecret.Data, "driver-backed secrets must not contain file data")
	assert.Equal(t, map[string]string{"sensitivity": "high", "com.docker.stack.namespace": "demo"}, createdSecret.Labels)

	assert.Equal(t, "vault", createdSecret.Driver)
	assert.Equal(t, map[string]string{"key": "apps/demo"}, createdSecret.DriverOptions)

	assert.Equal(t, "golang", createdSecret.TemplateDriver)
}

func TestResourceReconcilerDoesNotCreateMissingExternalResource(t *testing.T) {
	tests := []struct {
		name string

		configs    compose.Configs
		secrets    compose.Secrets
		errorMatch string
	}{
		{
			name: "config",

			configs:    compose.Configs{"external-config": {Alias: "external-config", External: true}},
			errorMatch: "external config external-config does not exist",
		},
		{
			name: "secret",

			secrets:    compose.Secrets{"external-secret": {Alias: "external-secret", External: true}},
			errorMatch: "external secret external-secret does not exist",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			configs := swarm.NewMockConfigManager(ctrl)
			secrets := swarm.NewMockSecretManager(ctrl)
			managers := &swarm.Swarm{Configs: configs, Secrets: secrets}

			if tt.name == "config" {
				configs.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil)
			} else {
				secrets.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil)
			}
			_, err := newResourceReconciler(managers).Reconcile(
				context.Background(),
				"demo",
				tt.configs,
				tt.secrets,
				nil,
			)
			require.ErrorContains(t, err, tt.errorMatch)

		})
	}
}
