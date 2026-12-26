package evaluators

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

func deletionFingerprint(stack string) string {
	return string(domain.AlertKindStackDeletionFailed) + ":" + stack
}

type deletionEvaluator struct{ store domain.Store }

func NewDeletionEvaluator(store domain.Store) Evaluator { return &deletionEvaluator{store: store} }

func (e *deletionEvaluator) Evaluate(ctx context.Context, event events.Envelope) ([]domain.AlertAction, error) {
	d, ok := event.Event.(*events.StackDeletion)
	if !ok {
		return nil, nil
	}
	if d.Kind == events.TypeStackDeletionPending || d.Kind == events.TypeStackDeletionConfirmed {
		return nil, nil
	}
	key := deletionFingerprint(d.StackName)
	if d.Kind != events.TypeStackDeletionFailed {
		return []domain.AlertAction{
			domain.NewResolveAction(key, event.ID, domain.ResolutionReasonRecovered, d.Message()),
		}, nil
	}
	alert, err := alertForFailure(
		ctx,
		e.store,
		domain.Alert{Fingerprint: key, Kind: domain.AlertKindStackDeletionFailed,
			ResourceType: domain.ResourceTypeStack, ResourceID: d.StackName,
			Title: "Stack deletion failed", Message: d.Message()},
	)
	if err != nil {
		return nil, err
	}
	alert.LatestEventID = event.ID
	return []domain.AlertAction{domain.NewRecordFailureAction(alert, openImmediately, false)}, nil
}
