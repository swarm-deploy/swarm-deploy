package cron

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
)

func TestModuleLeavesDisabledPortsNil(t *testing.T) {
	module, err := InitModule(config.CronSpec{Endpoint: "  "})
	require.NoError(t, err)
	require.False(t, module.Enabled)
	require.Nil(t, module.Client)
	require.Nil(t, module.Reader)
	require.Nil(t, module.Launcher)
	require.NoError(t, module.Close())
}

func TestModuleEnablesPlaintextClient(t *testing.T) {
	module, err := InitModule(config.CronSpec{Endpoint: "cron-controller:9443"})
	require.NoError(t, err)
	require.True(t, module.Enabled)
	require.NotNil(t, module.Client)
	require.NotNil(t, module.Reader)
	require.NotNil(t, module.Launcher)
	require.NoError(t, module.Close())
}
