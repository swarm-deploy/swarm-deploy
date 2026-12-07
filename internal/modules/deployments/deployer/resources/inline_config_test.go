package resources

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestReconcileInlineConfig(t *testing.T) {
	ctx := context.Background()
	loader := compose.NewFileLoaderWithReader(func(_ context.Context, path string) ([]byte, error) {
		assert.Equal(t, "compose.yaml", path)
		return []byte(`
configs:
  settings:
    content: |
      log_level: info
`), nil
	})
	file, err := loader.Load(ctx, "compose.yaml")
	require.NoError(t, err)

	ctrl := gomock.NewController(t)
	configs := swarm.NewMockConfigManager(ctrl)
	secrets := swarm.NewMockSecretManager(ctrl)
	configs.EXPECT().List(ctx, swarm.ListConfigsFilter{Names: []string{"demo_settings"}}).Return(nil, nil)
	configs.EXPECT().Create(ctx, swarm.CreateConfigRequest{
		Name: "demo_settings", Data: []byte("log_level: info\n"),
		Labels: map[string]string{"com.docker.stack.namespace": "demo"},
	}).Return("config-id", nil)

	resolved, err := NewWithManagers(configs, secrets).Reconcile(ctx, "demo", file.Compose.Configs, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, ResolvedResource{ID: "config-id", Name: "demo_settings"}, resolved.Configs["settings"])
}
