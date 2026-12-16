package evaluators

import (
	"context"
	"errors"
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
	alert, err := store.FindOpenByFingerprint(ctx, candidate.Fingerprint)
	if errors.Is(err, domain.ErrAlertNotFound) {
		return candidate, nil
	}
	if err != nil {
		return domain.Alert{}, fmt.Errorf("find open alert %q: %w", candidate.Fingerprint, err)
	}
	return alert, nil
}
