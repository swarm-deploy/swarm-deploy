package handlers

import (
	"context"
	"fmt"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
)

// GetNode returns one node from the latest observed Cluster snapshot.
func (h *handler) GetNode(ctx context.Context, params generated.GetNodeParams) (generated.GetNodeRes, error) {
	node, found, err := h.nodes.ReadByID(ctx, params.ID)
	if err != nil {
		return nil, fmt.Errorf("read node %q: %w", params.ID, err)
	}
	if !found {
		return nil, withStatusError(http.StatusNotFound, fmt.Errorf("node %q not found", params.ID))
	}
	mapped := toGeneratedNodes([]clusterdomain.Node{node})[0]
	return &mapped, nil
}
