package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

func (h *handler) AddNodeLabel(
	ctx context.Context,
	req *generated.NodeLabelCreateRequest,
	params generated.AddNodeLabelParams,
) (generated.AddNodeLabelRes, error) {
	if err := h.changeNodeLabel(ctx, events.NodeLabelsChangeRequested{
		NodeID: params.ID, Action: events.NodeLabelActionSet, Key: req.Key, Value: &req.Value,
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
	if err := h.changeNodeLabel(ctx, events.NodeLabelsChangeRequested{
		NodeID: params.ID, Action: events.NodeLabelActionSet, Key: params.Key, Value: &req.Value,
	}); err != nil {
		return nil, err
	}
	return &generated.UpdateNodeLabelNoContent{}, nil
}

func (h *handler) DeleteNodeLabel(ctx context.Context, params generated.DeleteNodeLabelParams) error {
	return h.changeNodeLabel(ctx, events.NodeLabelsChangeRequested{
		NodeID: params.ID, Action: events.NodeLabelActionRemove, Key: params.Key,
	})
}

func (h *handler) changeNodeLabel(ctx context.Context, request events.NodeLabelsChangeRequested) error {
	request.Key = strings.TrimSpace(request.Key)
	if request.Key == "" {
		return withStatusError(http.StatusBadRequest, "invalid_argument", "label key is required", nil)
	}
	if request.NodeID = strings.TrimSpace(request.NodeID); request.NodeID == "" {
		return withStatusError(http.StatusBadRequest, "invalid_argument", "node id is required", nil)
	}

	if err := h.eventDispatcher.Publish(ctx, &request); err != nil {
		slog.ErrorContext(ctx, "persist node label change request", "node_id", request.NodeID, "err", err)
	}

	var err error
	if request.Action == events.NodeLabelActionRemove {
		err = h.nodeManager.DeleteLabel(ctx, request.NodeID, request.Key)
	} else {
		err = h.nodeManager.SetLabel(ctx, swarm.NodeLabelUpdateRequest{
			NodeID: request.NodeID, Key: request.Key, Value: *request.Value,
		})
	}
	if err != nil {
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
