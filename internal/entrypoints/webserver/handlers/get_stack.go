package handlers

import (
	"context"
	"fmt"
	"net/http"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

// resolveStackIdentity coordinates existing configuration and catalog reads only.
// An empty configuration denotes an existing catalog-only stack.
func (h *handler) resolveStackIdentity(ctx context.Context, name string) (config.StackSpec, error) {
	if name == "" {
		return config.StackSpec{}, withStatusError(http.StatusBadRequest, "invalid_argument", "stack name is required", nil)
	}
	for _, stack := range h.stackProvider.Stacks() {
		if stack.Name == name {
			return stack, nil
		}
	}
	exists, err := h.services.Exists(ctx, servicedomain.Filter{Stacks: []string{name}})
	if err != nil {
		return config.StackSpec{}, fmt.Errorf("check catalog stack: %w", err)
	}
	if !exists {
		return config.StackSpec{}, withStatusError(http.StatusNotFound, "stack_not_found", "stack not found", nil)
	}
	return config.StackSpec{}, nil
}

func (h *handler) GetStack(ctx context.Context, params generated.GetStackParams) (generated.GetStackRes, error) {
	stackCfg, err := h.resolveStackIdentity(ctx, params.Stack)
	if err != nil {
		return nil, err
	}
	result := &generated.StackDetailsResponse{Name: params.Stack}
	result.Gitops.SetToNull()
	if stackCfg.Name == "" {
		return result, nil
	}
	snapshot, err := h.stateStore.Read(ctx)
	if err != nil {
		return nil, err
	}
	item, err := h.stackView(ctx, stackCfg, snapshot)
	if err != nil {
		return nil, err
	}
	result.Gitops = generated.NewNilGitOpsStackProjection(generated.GitOpsStackProjection{
		ComposeFile:               item.ComposeFile,
		Status:                    item.Status,
		LastError:                 item.LastError,
		LastCommit:                item.LastCommit,
		LastDeployAt:              item.LastDeployAt,
		SourceDigest:              item.SourceDigest,
		EffectivelyPausedServices: item.EffectivelyPausedServices,
		StackPauseActive:          item.StackPauseActive,
	})
	return result, nil
}
