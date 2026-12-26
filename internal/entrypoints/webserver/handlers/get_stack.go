package handlers

import (
	"context"
	"fmt"
	"net/http"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
)

// resolveStackIdentity coordinates existing configuration and catalog reads only.
// An empty configuration denotes an existing catalog-only stack.
func (h *handler) resolveStackIdentity(ctx context.Context, name string) (config.StackSpec, error) {
	if name == "" {
		return config.StackSpec{}, withStatusError(http.StatusBadRequest, fmt.Errorf("stack name is required"))
	}
	for _, stack := range h.stackProvider.Stacks() {
		if stack.Name == name {
			return stack, nil
		}
	}
	if h.deletions != nil {
		requests, err := h.deletions.List(ctx)
		if err != nil {
			return config.StackSpec{}, err
		}
		for _, d := range requests {
			if d.Stack == name {
				return config.StackSpec{Name: name}, nil
			}
		}
	}
	exists, err := h.services.StackExists(ctx, name)
	if err != nil {
		return config.StackSpec{}, fmt.Errorf("check catalog stack: %w", err)
	}
	if !exists {
		return config.StackSpec{}, withStatusError(http.StatusNotFound, fmt.Errorf("stack %s not found", name))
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
	if stackCfg.ComposeFile == "" && h.deletions != nil {
		requests, listErr := h.deletions.List(ctx)
		if listErr != nil {
			return nil, listErr
		}
		for _, d := range requests {
			if d.Stack == params.Stack {
				item.DeletionID = generated.NewOptString(d.ID)
				item.DeletionStatus = generated.NewOptString(d.Status)
			}
		}
	}
	result.Gitops = generated.NewNilGitOpsStackProjection(generated.GitOpsStackProjection{
		DeletionID: item.DeletionID, DeletionStatus: item.DeletionStatus,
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
