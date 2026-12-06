package handlers

import (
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
