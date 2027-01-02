package tools

import (
	"context"
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	clusterrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestListNodesExecute(t *testing.T) {
	store := clusterrepository.NewNodeRepository(testutil.OpenSQLite(t))
	require.NoError(t, store.ReplaceSnapshot(t.Context(), []clusterdomain.Node{
		{
			ID:                   "node-1",
			Hostname:             "manager-1",
			Status:               "ready",
			Availability:         "active",
			ManagerStatus:        "leader",
			EngineVersion:        "28.3.0",
			Plugins:              map[string][]string{"Network": {"overlay"}, "Volume": {"local", "vieux/sshfs:latest"}},
			PlatformOS:           "linux",
			PlatformArchitecture: "aarch64",
			Addr:                 "10.0.0.1",
			CPUNano:              8_000_000_000,
			MemoryBytes:          34_359_738_368,
			Labels:               map[string]string{"zone": "east"},
		},
	}))
	tool := NewListNodes(store)

	response, err := tool.Execute(context.Background(), routing.Request{})
	require.NoError(t, err, "execute swarm_node_list tool")

	var payload struct {
		Nodes []clusterdomain.Node `json:"nodes"`
	}

	encoded, err := json.Marshal(response.Payload)
	require.NoError(t, err, "encode response payload")
	assert.JSONEq(t, `{"nodes":[{"id":"node-1","hostname":"manager-1","status":"ready",
		"availability":"active","manager_status":"leader","engine_version":"28.3.0","addr":"10.0.0.1",
		"platform_os":"linux","platform_architecture":"aarch64",
		"plugins":{"Network":["overlay"],"Volume":["local","vieux/sshfs:latest"]},
		"cpu_nano":8000000000,"memory_bytes":34359738368,"labels":{"zone":"east"}}]}`, string(encoded))
	require.NoError(t, json.Unmarshal(encoded, &payload), "decode response")
	require.Len(t, payload.Nodes, 1, "expected one node")
	assert.Equal(t, "node-1", payload.Nodes[0].ID, "unexpected node id")
	assert.Equal(t, "manager-1", payload.Nodes[0].Hostname, "unexpected hostname")
	assert.Equal(t, int64(8_000_000_000), payload.Nodes[0].CPUNano, "unexpected cpu")
	assert.Equal(t, int64(34_359_738_368), payload.Nodes[0].MemoryBytes, "unexpected memory")
}
