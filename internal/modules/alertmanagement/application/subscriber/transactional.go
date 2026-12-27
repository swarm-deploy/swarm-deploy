package subscriber

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

// LatestConsumer applies a source event only when it advances the resource projection.
type LatestConsumer interface {
	// ConsumeLatest atomically records the source event and applies accepted changes.
	ConsumeLatest(ctx context.Context, id, resource string, at time.Time, apply func(context.Context) error) error
}

// TransactionalSubscriber joins source deduplication and the alert lifecycle in one transaction.
type TransactionalSubscriber struct {
	// Subscriber evaluates source events and applies their alert actions.
	*Subscriber
	consumer LatestConsumer
}

// NewTransactionalSubscriber constructs the durable alert projection.
func NewTransactionalSubscriber(consumer LatestConsumer, handler *Subscriber) *TransactionalSubscriber {
	return &TransactionalSubscriber{Subscriber: handler, consumer: consumer}
}

// Handle applies each source publication once, even across retry and restart.
func (s *TransactionalSubscriber) Handle(ctx context.Context, event events.Envelope) error {
	var resource string
	switch e := event.Event.(type) {
	case *events.ConfigurationChanged:
		resource = "configuration"
		if e.PreviousRepository != "" {
			resource = "repository:" + e.PreviousRepository
		}
	case *events.DeploySuccess:
		resource = "stack:" + e.StackName
	case *events.DeployFailed:
		resource = "stack:" + e.StackName
	case *events.DeployPreparationFailed:
		resource = "stack:" + e.StackName
	case *events.DeployInterrupted:
		resource = "stack:" + e.StackName
	case *events.StackDeletion:
		resource = "stack:" + e.StackName
	case *events.NodeDisconnected:
		resource = "node:" + e.NodeID
	case *events.NodeConnected:
		resource = "node:" + e.NodeID
	case *events.GitPullFailed:
		resource = "repository:" + e.Repository
	case *events.GitPullSucceeded:
		resource = "repository:" + e.Repository
	case *events.MessengerUnavailable:
		resource = domain.MessengerFingerprint(domain.AlertKindMessengerUnavailable, e.ResourceID)
	case *events.MessengerAvailable:
		resource = domain.MessengerFingerprint(domain.AlertKindMessengerUnavailable, e.ResourceID)
	case *events.MessengerMisconfigured:
		resource = domain.MessengerFingerprint(domain.AlertKindMessengerMisconfigured, e.ResourceID)
	case *events.MessengerDeliverySucceeded:
		resource = domain.MessengerFingerprint(domain.AlertKindMessengerMisconfigured, e.ResourceID)
	case *events.ServiceMissed:
		resource = "service:" + e.StackName + "/" + e.ServiceName
	case *events.ServiceDrifted:
		resource = "service:" + e.StackName + "/" + e.ServiceName
	case *events.ServiceDriftFixed:
		resource = "service:" + e.StackName + "/" + e.ServiceName
	case *events.ServiceRemovedFromDesired:
		resource = "service:" + e.StackName + "/" + e.ServiceName
	default:
		return nil
	}
	return s.consumer.ConsumeLatest(ctx, event.ID, resource, event.OccurredAt, func(ctx context.Context) error {
		return s.Subscriber.Handle(ctx, event)
	})
}
