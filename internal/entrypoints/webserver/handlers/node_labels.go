package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

func (h *handler) AddNodeLabel(
	ctx context.Context,
	req *generated.NodeLabelCreateRequest,
	params generated.AddNodeLabelParams,
) (generated.AddNodeLabelRes, error) {
	key := strings.TrimSpace(req.Key)
	if key == "" {
		return nil, withStatusError(http.StatusBadRequest, "invalid_argument", "label key is required", nil)
	}

	if err := h.setNodeLabel(ctx, swarm.NodeLabelUpdateRequest{
		NodeID: params.ID,
		Key:    key,
		Value:  req.Value,
	}); err != nil {
		return nil, err
	}
	return &generated.AddNodeLabelNoContent{}, nil
}

func (h *handler) UpdateNodeLabel(
	ctx context.Context,
	req *generated.NodeLabelUpdateRequest,
	params generated.UpdateNodeLabelParams,
) (generated.UpdateNodeLabelRes, error) {
	key := strings.TrimSpace(params.Key)
	if key == "" {
		return nil, withStatusError(http.StatusBadRequest, "invalid_argument", "label key is required", nil)
	}

	if err := h.setNodeLabel(ctx, swarm.NodeLabelUpdateRequest{
		NodeID: params.ID,
		Key:    key,
		Value:  req.Value,
	}); err != nil {
		return nil, err
	}
	return &generated.UpdateNodeLabelNoContent{}, nil
}

func (h *handler) DeleteNodeLabel(ctx context.Context, params generated.DeleteNodeLabelParams) error {
	key := strings.TrimSpace(params.Key)
	if key == "" {
		return withStatusError(http.StatusBadRequest, "invalid_argument", "label key is required", nil)
	}

	if err := h.nodeManager.DeleteLabel(ctx, params.ID, key); err != nil {
		return nodeLabelError(err)
	}

	return nil
}

func (h *handler) setNodeLabel(ctx context.Context, req swarm.NodeLabelUpdateRequest) error {
	if strings.TrimSpace(req.NodeID) == "" {
		return withStatusError(http.StatusBadRequest, "invalid_argument", "node id is required", nil)
	}

	if err := h.nodeManager.SetLabel(ctx, req); err != nil {
		return nodeLabelError(err)
	}

	return nil
}

func nodeLabelError(err error) error {
	switch {
	case errors.Is(err, swarm.ErrNodeNotFound):
		return withStatusError(http.StatusNotFound, "node_not_found", "node not found", err)
	case errors.Is(err, swarm.ErrNodeUpdateConflict):
		return withStatusError(http.StatusConflict, "node_update_conflict",
			"node changed while updating labels; refresh and retry", err)
	default:
		return internalError(err, "unable to update node labels")
	}
}
