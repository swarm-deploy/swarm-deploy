package handlers

import (
	"context"
	"fmt"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	resourcenetwork "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/network"
)

func (h *handler) ListNetworks(
	ctx context.Context,
	params generated.ListNetworksParams,
) (*generated.NetworksResponse, error) {
	networks, err := h.networks.ReadAll(ctx, resourcenetwork.Filter{Stacks: params.Stack})
	if err != nil {
		return nil, fmt.Errorf("list docker networks: %w", err)
	}

	return &generated.NetworksResponse{
		Networks: toGeneratedNetworks(networks),
	}, nil
}
