package evaluators

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

// MessengerEvaluator evaluates messenger availability and channel configuration.
type MessengerEvaluator struct {
	store domain.Store
}

// NewMessengerEvaluator reads open messenger incidents.
func NewMessengerEvaluator(store domain.Store) *MessengerEvaluator {
	return &MessengerEvaluator{store: store}
}

// Evaluate returns the action for a messenger failure or recovery.
func (e *MessengerEvaluator) Evaluate(ctx context.Context, event events.Envelope) ([]domain.AlertAction, error) {
	switch source := event.Event.(type) {
	case *events.MessengerUnavailable:
		return e.evaluateFailure(ctx, event.ID, domain.AlertKindMessengerUnavailable,
			source.ResourceID, "Messenger unavailable", source.Description, source.ErrorCode)
	case *events.MessengerAvailable:
		return []domain.AlertAction{domain.NewResolveAction(
			domain.MessengerFingerprint(domain.AlertKindMessengerUnavailable, source.ResourceID),
			event.ID, domain.ResolutionReasonRecovered, "Messenger connectivity recovered",
		)}, nil
	case *events.MessengerMisconfigured:
		return e.evaluateFailure(ctx, event.ID, domain.AlertKindMessengerMisconfigured,
			source.ResourceID, "Messenger misconfigured", source.Description, source.ErrorCode)
	case *events.MessengerDeliverySucceeded:
		return []domain.AlertAction{domain.NewResolveAction(
			domain.MessengerFingerprint(domain.AlertKindMessengerMisconfigured, source.ResourceID),
			event.ID, domain.ResolutionReasonRecovered, "Messenger configuration recovered",
		)}, nil
	default:
		return nil, nil
	}
}

func (e *MessengerEvaluator) evaluateFailure(
	ctx context.Context, eventID string, kind domain.AlertKind, resourceID, title, message, errorCode string,
) ([]domain.AlertAction, error) {
	alert, err := alertForFailure(ctx, e.store, domain.Alert{
		Fingerprint: domain.MessengerFingerprint(kind, resourceID), Kind: kind,
		ResourceType: domain.ResourceTypeMessenger, ResourceID: resourceID,
	})
	if err != nil {
		return nil, err
	}
	alert.Title, alert.Message, alert.ErrorCode, alert.LatestEventID = title, message, errorCode, eventID
	return []domain.AlertAction{domain.NewRecordFailureAction(alert, openImmediately, false)}, nil
}
