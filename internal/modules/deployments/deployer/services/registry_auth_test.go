package services

import (
	"os"
	"path/filepath"
	"testing"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/registry"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestRegistryAuthTargetsUsesSuccessfulApply(t *testing.T) {
	for _, operation := range []string{"create", "update"} {
		t.Run(operation, func(t *testing.T) {
			t.Setenv("DOCKER_AUTH_CONFIG", `{"auths":{"registry.example":{"username":"synthetic","password":"A"}}}`)
			manager := swarm.NewMockServiceManager(gomock.NewController(t))
			applier := New(manager, registry.NewAuthManager())
			spec := serviceSpec("api", "registry.example/api:1")
			current := service("api-id", 7, spec)
			if operation == "create" {
				manager.EXPECT().Inspect(gomock.Any(), spec.Name).Return(dockerswarm.Service{}, swarm.ErrServiceNotFound)
				manager.EXPECT().Create(gomock.Any(), spec, gomock.Any()).Return(current.ID, nil)
			} else {
				manager.EXPECT().Inspect(gomock.Any(), spec.Name).Return(current, nil)
				manager.EXPECT().Update(gomock.Any(), current.ID, current.Version, spec, gomock.Any()).Return(nil)
			}
			_, err := applier.Apply(t.Context(), "demo", []dockerswarm.ServiceSpec{spec}, ApplyOptions{})
			require.NoError(t, err)
			targets, err := applier.RegistryAuthTargets("demo",
				compose.Services{{Name: "api", Image: "registry.example/api:1"}},
				[]swarm.StackService{{ID: current.ID, Name: "api", ServiceSpec: spec}})

			require.NoError(t, err)
			assert.Empty(t, targets, "maintenance must reuse credentials written by an ordinary deployment")
		})
	}
}

func TestRegistryAuthTargetsOnlySelectsChangedRegistry(t *testing.T) {
	t.Setenv("DOCKER_AUTH_CONFIG", "")
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	writeRegistryAuth(t, dir, "A")
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	applier := New(manager, registry.NewAuthManager())
	spec := serviceSpec("api", "registry.example/api:1")
	current := service("api-id", 7, spec)
	manager.EXPECT().Inspect(gomock.Any(), spec.Name).Return(current, nil)
	manager.EXPECT().Update(gomock.Any(), current.ID, current.Version, spec, gomock.Any()).Return(nil)
	require.NoError(t, applier.RefreshRegistryAuth(t.Context(), "demo", []dockerswarm.ServiceSpec{spec}))

	// A newly configured registry must not invalidate another service's successful auth write.
	replacement := filepath.Join(dir, "replacement.json")
	require.NoError(t, os.WriteFile(replacement, []byte(`{"auths":{
  "registry.example":{"username":"robot","password":"A"},
  "other.example":{"username":"robot","password":"B"}
}}`), 0o600))
	require.NoError(t, os.Rename(replacement, filepath.Join(dir, "config.json")))
	targets, err := applier.RegistryAuthTargets("demo", compose.Services{
		{Name: "api", Image: "registry.example/api:1"}, {Name: "worker", Image: "other.example/worker:1"},
	}, []swarm.StackService{
		{ID: current.ID, Name: "api", ServiceSpec: spec},
		{ID: "worker-id", Name: "worker", ServiceSpec: serviceSpec("worker", "other.example/worker:1")},
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"worker"}, targets)
}

func TestRegistryAuthTargetsPreservesAnonymousStateAndLookupErrors(t *testing.T) {
	for _, config := range []string{`{"auths":{}}`, `{"auths":`} {
		t.Run(config, func(t *testing.T) {
			t.Setenv("DOCKER_AUTH_CONFIG", config)
			manager := swarm.NewMockServiceManager(gomock.NewController(t))
			targets, err := New(manager, registry.NewAuthManager()).RegistryAuthTargets("demo",
				compose.Services{{Name: "api", Image: "registry.example/api:1"}}, nil)
			assert.Empty(t, targets)
			if config == `{"auths":{}}` {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "decode docker auth config")
			}
		})
	}
}
