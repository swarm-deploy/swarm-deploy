package swarm

import (
	"context"

	dockernetwork "github.com/docker/docker/api/types/network"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type traceableNetworkManager struct {
	tracer         trace.Tracer
	networkManager NetworkManager
}

func traceNetworkManager(tracer trace.Tracer, networkManager NetworkManager) NetworkManager {
	return &traceableNetworkManager{
		tracer:         tracer,
		networkManager: networkManager,
	}
}

func (t traceableNetworkManager) Get(
	ctx context.Context, name string, options ...dockernetwork.InspectOptions,
) (Network, error) {
	ctx, span := t.tracer.Start(ctx, "swarm.GetNetwork", trace.WithAttributes(
		tracing.ResourceNetworkName.String(name),
	))
	defer span.End()

	network, err := t.networkManager.Get(ctx, name, options...)
	if err != nil {
		tracing.FailSpan(span, err)
		return Network{}, err
	}

	span.SetAttributes(tracing.ResourceNetworkID.String(network.ID))
	span.SetStatus(codes.Ok, "")

	return network, nil
}

func (t traceableNetworkManager) List(ctx context.Context, filter ListNetworksFilter) ([]Network, error) {
	ctx, span := t.tracer.Start(ctx, "swarm.ListNetworks", trace.WithAttributes(
		tracing.ResourceStackName.StringSlice(filter.Stacks),
	))
	defer span.End()

	networks, err := t.networkManager.List(ctx, filter)
	if err != nil {
		tracing.FailSpan(span, err)
		return nil, err
	}

	span.SetStatus(codes.Ok, "")

	return networks, nil
}

func (t traceableNetworkManager) Map(ctx context.Context, ids []string) (map[string]Network, error) {
	ctx, span := t.tracer.Start(ctx, "swarm.MapNetworks", trace.WithAttributes(
		tracing.ResourceNetworkID.StringSlice(ids),
	))
	defer span.End()

	networks, err := t.networkManager.Map(ctx, ids)
	if err != nil {
		tracing.FailSpan(span, err)
		return nil, err
	}

	span.SetStatus(codes.Ok, "")

	return networks, nil
}

func (t traceableNetworkManager) Create(ctx context.Context, req CreateNetworkRequest) (string, error) {
	ctx, span := t.tracer.Start(ctx, "swarm.CreateNetwork", trace.WithAttributes(
		tracing.ResourceNetworkName.String(req.Name),
	))
	defer span.End()

	id, err := t.networkManager.Create(ctx, req)
	if err != nil {
		tracing.FailSpan(span, err)
		return "", err
	}

	span.SetAttributes(
		tracing.ResourceNetworkID.String(id),
	)
	span.SetStatus(codes.Ok, "")

	return id, nil
}

func (t traceableNetworkManager) Remove(ctx context.Context, id string) error {
	ctx, span := t.tracer.Start(ctx, "swarm.RemoveNetwork", trace.WithAttributes(tracing.ResourceNetworkID.String(id)))
	defer span.End()
	err := t.networkManager.Remove(ctx, id)
	if err != nil {
		tracing.FailSpan(span, err)
	}
	return err
}
