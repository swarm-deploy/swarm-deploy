package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	resourcenetwork "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/network"
)

// GetNetwork returns detailed runtime metadata for one Docker network.
func (h *handler) GetNetwork(
	ctx context.Context,
	params generated.GetNetworkParams,
) (generated.GetNetworkRes, error) {
	network, err := h.networks.Find(ctx, params.NetworkID)
	if errors.Is(err, resourcenetwork.ErrNotFound) {
		return nil, withStatusError(http.StatusNotFound, "network_not_found", "network not found", err)
	}
	if errors.Is(err, resourcenetwork.ErrAmbiguous) {
		return nil, withStatusError(http.StatusConflict, "network_ambiguous", "multiple networks match this name", err)
	}
	if err != nil {
		return nil, fmt.Errorf("get docker network: %w", err)
	}

	mapped := toGeneratedNetwork(network)

	return &mapped, nil
}
