package handlers

import (
	"context"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	servicemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

func (h *handler) ListServices(
	ctx context.Context, params generated.ListServicesParams,
) (*generated.ServicesResponse, error) {
	if h.services == nil {
		return &generated.ServicesResponse{Services: []generated.ServiceInfo{}}, nil
	}
	snapshot := model.Runtime{}
	if h.stateStore != nil {
		var err error
		snapshot, err = h.stateStore.Read(ctx)
		if err != nil {
			return nil, err
		}
	}
	var services []servicemodel.Info
	var err error
	if stack, filtered := params.Stack.Get(); filtered {
		services, err = h.services.ReadByStack(ctx, stack)
	} else {
		services, err = h.services.ReadAll(ctx)
	}
	if err != nil {
		return nil, err
	}
	return &generated.ServicesResponse{Services: toGeneratedServiceInfos(services, snapshot)}, nil
}
