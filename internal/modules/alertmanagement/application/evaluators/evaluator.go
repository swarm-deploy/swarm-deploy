package evaluators

import (
	"context"
	"fmt"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

// Evaluator derives alert actions from a source event.
type Evaluator interface {
	// Evaluate returns the actions in the order in which they should be applied.
	Evaluate(ctx context.Context, event events.Envelope) ([]domain.AlertAction, error)
}

const (
	openImmediately           uint64 = 1
	temporaryFailureThreshold uint64 = 3
)

func alertForFailure(ctx context.Context, store domain.Store, candidate domain.Alert) (domain.Alert, error) {
	if candidate.Fingerprint == "" {
		return candidate, nil
	}
	alert, err := store.Find(ctx, domain.FindFilter{Status: domain.AlertStatusOpen, Fingerprint: candidate.Fingerprint})
	if err != nil {
		return domain.Alert{}, fmt.Errorf("find open alert %q: %w", candidate.Fingerprint, err)
	}
	if alert == nil {
		return candidate, nil
	}
	return *alert, nil
}
