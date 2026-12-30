package deployer

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestResourceReconcilerFiltersBulkListsByResourceName(t *testing.T) {
	var configNames []string
	var secretNames []string

	ctrl := gomock.NewController(t)
	configs := swarm.NewMockConfigManager(ctrl)
	secrets := swarm.NewMockSecretManager(ctrl)
	managers := &swarm.Swarm{Configs: configs, Secrets: secrets}
	configs.EXPECT().List(gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, filter swarm.ListConfigsFilter) { configNames = filter.Names }).
		Return([]swarm.Config{
			{ID: "config-id", Name: "demo_app-config"},
			{ID: "external-config-id", Name: "shared-config"},
		}, nil)
	secrets.EXPECT().List(gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, filter swarm.ListSecretsFilter) { secretNames = filter.Names }).
		Return([]swarm.Secret{
			{ID: "secret-id", Name: "demo_db-password", Labels: map[string]string{"com.docker.stack.namespace": "demo"}},
			{ID: "rotated-secret-id", Name: "demo-api-token-abc123", Labels: map[string]string{"com.docker.stack.namespace": "demo"}},
		}, nil)
	_, err := newResourceReconciler(managers).Reconcile(
		context.Background(),
		"demo",
		compose.Configs{
			"app-config":    {Alias: "app-config", File: "unused"},
			"shared-config": {Alias: "shared-config", External: true},
		},
		compose.Secrets{
			"db-password": {Alias: "db-password", File: "unused"},
			"api-token":   {Alias: "api-token", Name: "demo-api-token-abc123", File: "unused"},
		},
		nil,
	)
	require.NoError(t, err)

	assert.ElementsMatch(t, []string{"demo_app-config", "shared-config"}, configNames)
	assert.ElementsMatch(t, []string{"demo_db-password", "demo-api-token-abc123"}, secretNames)
}
