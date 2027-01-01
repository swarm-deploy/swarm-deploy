package handlers

import (
	"context"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	resourcegraph "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/graph"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

func (h *handler) GetGraph(ctx context.Context) (*generated.GraphResponse, error) {
	services, err := h.services.List(ctx, servicedomain.ListFilter{})
	if err != nil {
		return nil, err
	}
	built := resourcegraph.NewBuilder().Build(services)

	return toGeneratedGraph(built), nil
}
