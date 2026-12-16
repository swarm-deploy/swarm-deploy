package evaluators

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

// ServiceDriftEvaluator evaluates service drift, repair and removal events.
type ServiceDriftEvaluator struct {
	store domain.Store
}

// NewServiceDriftEvaluator reads open service drift incidents.
func NewServiceDriftEvaluator(store domain.Store) *ServiceDriftEvaluator {
	return &ServiceDriftEvaluator{store: store}
}

// Evaluate returns an action for drift that persists beyond the current reconciliation.
func (e *ServiceDriftEvaluator) Evaluate(ctx context.Context, event events.Envelope) ([]domain.AlertAction, error) {
	switch source := event.Event.(type) {
	case *events.ServiceMissed:
		return e.serviceDrift(ctx, event.ID, source.StackName, source.ServiceName, source.Commit, "service is missing",
			source.Resolved)
	case *events.ServiceDrifted:
		return e.serviceDrift(ctx, event.ID, source.StackName, source.ServiceName, source.Commit, source.Reason,
			source.Resolved)
	case *events.ServiceDriftFixed:
		return []domain.AlertAction{domain.NewResolveAction(
			domain.ServiceDriftFingerprint(source.StackName, source.ServiceName),
			event.ID, domain.ResolutionReasonRecovered, "Service drift resolved")}, nil
	case *events.ServiceRemovedFromDesired:
		return []domain.AlertAction{domain.NewResolveAction(
			domain.ServiceDriftFingerprint(source.StackName, source.ServiceName),
			event.ID, domain.ResolutionReasonResourceRemoved, "Service removed from desired configuration")}, nil
	default:
		return nil, nil
	}
}

func (e *ServiceDriftEvaluator) serviceDrift(
	ctx context.Context, eventID, stackName, serviceName, commit, reason string, resolved bool,
) ([]domain.AlertAction, error) {
	if resolved {
		return nil, nil
	}
	alert, err := alertForFailure(ctx, e.store, domain.Alert{
		Fingerprint: domain.ServiceDriftFingerprint(stackName, serviceName), Kind: domain.AlertKindServiceDrift,
		ResourceType: domain.ResourceTypeService, ResourceID: stackName + "/" + serviceName,
		Title: "Service drift detected",
	})
	if err != nil {
		return nil, err
	}
	alert.Message, alert.Commit, alert.LatestEventID = reason, commit, eventID
	return []domain.AlertAction{domain.NewRecordFailureAction(alert, openImmediately, false)}, nil
}
