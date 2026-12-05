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
		return nil, withStatusError(http.StatusNotFound, fmt.Errorf("%w: %q", resourcenetwork.ErrNotFound, params.NetworkID))
	}
	if errors.Is(err, resourcenetwork.ErrAmbiguous) {
		return nil, withStatusError(http.StatusConflict, fmt.Errorf("%w: %q", err, params.NetworkID))
	}
	if err != nil {
		return nil, fmt.Errorf("get docker network: %w", err)
	}

	mapped := toGeneratedNetwork(network)

	return &mapped, nil
}
