package lifecycle

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

// Lifecycle applies alert changes within the caller's transaction.
type Lifecycle interface {
	// Apply applies actions at the source event time in order and stops on the first error.
	Apply(ctx context.Context, actions []domain.AlertAction, occurredAt time.Time) error
}

type alertLifecycle struct {
	store      domain.Store
	publisher  Publisher
	recipients func(domain.AlertKind, string) []events.AlertRecipient
	now        func() time.Time
	newID      func() string
}

// NewLifecycle constructs the alert lifecycle.
func NewLifecycle(
	store domain.Store, publisher Publisher, recipients func(domain.AlertKind, string) []events.AlertRecipient,
) *alertLifecycle {
	return &alertLifecycle{
		store: store, publisher: publisher, recipients: recipients, now: time.Now, newID: uuid.NewString,
	}
}

func (l *alertLifecycle) Apply(ctx context.Context, actions []domain.AlertAction, occurredAt time.Time) error {
	now := occurredAt
	if now.IsZero() {
		now = l.now()
	}
	for _, action := range actions {
		if err := l.apply(ctx, action, now); err != nil {
			return fmt.Errorf("apply alert action %s: %w", action.Kind, err)
		}
	}
	return nil
}

func (l *alertLifecycle) apply(ctx context.Context, action domain.AlertAction, now time.Time) error {
	switch action.Kind {
	case domain.AlertActionRecordFailure:
		if action.Alert.LatestEventID == "" {
			return fmt.Errorf("missing failure event ID for alert %q", action.Alert.Fingerprint)
		}
		if action.OpenAfter > 1 && !action.TrackFailureStreak {
			return fmt.Errorf("opening threshold %d requires tracking the failure streak for alert %q",
				action.OpenAfter, action.Alert.Fingerprint)
		}
		return l.recordFailure(ctx, action, now)
	case domain.AlertActionResolve:
		return l.resolve(ctx, action.Alert, now)
	case domain.AlertActionResetFailureStreak:
		return l.store.ResetFailureStreak(ctx, action.Alert.Fingerprint)
	case domain.AlertActionResetFailureStreaksExcept:
		return l.store.ResetFailureStreaksExcept(ctx, action.KeepFailureStreaks)
	default:
		return fmt.Errorf("unknown alert action %q", action.Kind)
	}
}

func (l *alertLifecycle) recordFailure(ctx context.Context, action domain.AlertAction, now time.Time) error {
	alert := action.Alert
	failures := uint64(1)
	if action.TrackFailureStreak {
		var err error
		failures, err = l.store.IncrementFailureStreak(ctx, alert.Fingerprint)
		if err != nil {
			return fmt.Errorf("increment failure streak for %q: %w", alert.Fingerprint, err)
		}
	}
	if alert.ID == "" && failures < action.OpenAfter {
		return nil
	}

	alert.UpdatedAt = now
	appendFindings(&alert, action.Findings, now)
	if alert.ID != "" {
		alert.Occurrences++
		if err := l.store.Update(ctx, alert); err != nil {
			return fmt.Errorf("update alert %q: %w", alert.Fingerprint, err)
		}
		return nil
	}

	alert.ID = l.newID()
	alert.Status = domain.AlertStatusOpen
	alert.Occurrences = failures
	alert.OpenedAt = now
	alert.OpenEventID = alert.LatestEventID
	if err := l.store.Create(ctx, alert); err != nil {
		return fmt.Errorf("create alert %q: %w", alert.Fingerprint, err)
	}
	return l.publisher.Publish(ctx, &events.AlertOpened{
		Alert: alertSnapshot(alert), Recipients: l.recipients(alert.Kind, alert.ResourceID),
	})
}

func appendFindings(alert *domain.Alert, findings []domain.Finding, now time.Time) {
	for _, finding := range findings {
		if finding.Code == "" || slices.ContainsFunc(alert.Findings, func(existing domain.Finding) bool {
			return existing.Code == finding.Code && existing.Summary == finding.Summary
		}) {
			continue
		}
		finding.DetectedAt = now.UTC()
		alert.Findings = append(alert.Findings, finding)
	}
}

func (l *alertLifecycle) resolve(ctx context.Context, incoming domain.Alert, now time.Time) error {
	if incoming.Resolution == nil {
		return fmt.Errorf("missing resolution for alert %q", incoming.Fingerprint)
	}
	if incoming.Resolution.EventID == "" {
		return fmt.Errorf("missing resolution event ID for alert %q", incoming.Fingerprint)
	}
	if incoming.Fingerprint == "" {
		return nil
	}
	alert, err := l.store.Find(ctx, domain.FindFilter{Status: domain.AlertStatusOpen, Fingerprint: incoming.Fingerprint})
	if err != nil {
		return fmt.Errorf("find open alert %q: %w", incoming.Fingerprint, err)
	}
	if alert == nil {
		return nil
	}
	alert.Status = domain.AlertStatusResolved
	alert.UpdatedAt, alert.ResolvedAt = now, &now
	alert.Resolution = incoming.Resolution
	if err = l.store.Update(ctx, *alert); err != nil {
		return fmt.Errorf("resolve alert %q: %w", alert.Fingerprint, err)
	}
	return l.publisher.Publish(ctx, &events.AlertResolved{
		Alert: alertSnapshot(*alert), Recipients: l.recipients(alert.Kind, alert.ResourceID),
	})
}
