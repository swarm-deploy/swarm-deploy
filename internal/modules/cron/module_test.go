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
	require.NoError(t, module.Close())
}
