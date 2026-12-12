package handlers

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	clusterrepo "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func TestGetNodeReturnsOneObservedNodeAndNotFound(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	nodes := clusterrepo.NewNodeRepository(db)
	require.NoError(t, nodes.ReplaceSnapshot(t.Context(), []clusterdomain.Node{
		{ID: "node-a", Hostname: "worker-a", Status: "ready"},
		{ID: "node-b", Hostname: "worker-b", Status: "down"},
	}))
	h := &handler{nodes: nodes}
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)
	for _, tc := range []struct {
		id     string
		status int
		body   string
	}{
		{id: "node-a", status: http.StatusOK, body: `"hostname":"worker-a"`},
		{id: "missing", status: http.StatusNotFound},
	} {
		t.Run(tc.id, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/nodes/"+tc.id, nil))
			assert.Equal(t, tc.status, recorder.Code)
			if tc.body != "" {
				assert.Contains(t, recorder.Body.String(), tc.body)
				assert.NotContains(t, recorder.Body.String(), "worker-b")
			}
		})
	}
}

func TestNodeEndpointsReturnPlatformFields(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	nodes := clusterrepo.NewNodeRepository(db)
	require.NoError(t, nodes.ReplaceSnapshot(t.Context(), []clusterdomain.Node{
		{ID: "current", Hostname: "worker", PlatformOS: "linux", PlatformArchitecture: "aarch64"},
	}))
	// Simulate a snapshot persisted before platform fields were introduced.
	_, err = db.Exec(t.Context(), "INSERT INTO nodes (id, hostname, payload) VALUES (?, ?, ?)",
		"legacy", "old-worker", `{"status":"ready"}`)
	require.NoError(t, err)
	h := &handler{nodes: nodes}
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)

	for _, tc := range []struct {
		path string
		list bool
	}{
		{path: "/api/v1/nodes", list: true},
		{path: "/api/v1/nodes/current"},
		{path: "/api/v1/nodes/legacy"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, tc.path, nil))
			require.Equal(t, http.StatusOK, recorder.Code)
			var items []map[string]any
			if tc.list {
				var response struct {
					Nodes []map[string]any `json:"nodes"`
				}
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
				items = response.Nodes
				require.Len(t, items, 2)
			} else {
				var item map[string]any
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &item))
				items = append(items, item)
			}
			for _, item := range items {
				if item["id"] == "current" {
					assert.Equal(t, "linux", item["platform_os"])
					assert.Equal(t, "aarch64", item["platform_architecture"])
				} else {
					assert.Equal(t, "", item["platform_os"])
					assert.Equal(t, "", item["platform_architecture"])
				}
			}
		})
	}
}
