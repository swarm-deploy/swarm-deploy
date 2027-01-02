package evaluators

import (
	"cmp"
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

// NodeEvaluator evaluates Swarm node connectivity events.
type NodeEvaluator struct {
	store domain.Store
}

// NewNodeEvaluator reads open node incidents.
func NewNodeEvaluator(store domain.Store) *NodeEvaluator {
	return &NodeEvaluator{store: store}
}

// Evaluate returns the action for a node disconnection or recovery.
func (e *NodeEvaluator) Evaluate(ctx context.Context, event events.Envelope) ([]domain.AlertAction, error) {
	switch source := event.Event.(type) {
	case *events.NodeDisconnected:
		message := "Swarm node is not ready"
		if source.StatusMessage != "" {
			message = cmp.Or(source.NodeName, source.NodeID) + ": " + source.StatusMessage
		}
		alert, err := alertForFailure(ctx, e.store, domain.Alert{
			Fingerprint: domain.NodeDisconnectedFingerprint(source.NodeID), Kind: domain.AlertKindNodeDisconnected,
			ResourceType: domain.ResourceTypeNode, ResourceID: source.NodeID, Title: "Node disconnected",
			Message: message,
		})
		if err != nil {
			return nil, err
		}
		alert.LatestEventID = event.ID
		return []domain.AlertAction{domain.NewRecordFailureAction(alert, openImmediately, false)}, nil
	case *events.NodeConnected:
		return []domain.AlertAction{domain.NewResolveAction(domain.NodeDisconnectedFingerprint(source.NodeID),
			event.ID, domain.ResolutionReasonRecovered, "Swarm node reconnected")}, nil
	default:
		return nil, nil
	}
}
