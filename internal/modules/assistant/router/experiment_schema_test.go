//go:build tool_load_experiment

package router

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExportExperimentRouterSchema(t *testing.T) {
	path := os.Getenv("EXPERIMENT_ROUTER_SCHEMA")
	if path == "" {
		t.Skip("schema export only for the explicit provider compatibility smoke test")
	}
	data, err := json.Marshal(routeDecisionSchema())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))
}
