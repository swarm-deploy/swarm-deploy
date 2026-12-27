package subscriber

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application"
)

// Subscriber forwards successful deployment facts to the service catalog application.
type Subscriber struct {
	catalog *application.Catalog
}

// NewSubscriber creates a service catalog event adapter.
func NewSubscriber(catalog *application.Catalog) *Subscriber {
	return &Subscriber{catalog: catalog}
}

func (s *Subscriber) Name() string {
	return "save-service-metadata"
}

// Handle requests catalog collection and application for DeploySuccess events.
func (s *Subscriber) Handle(ctx context.Context, event events.Envelope) error {
	if d, ok := event.Event.(*events.StackDeletion); ok {
		return s.catalog.ReleaseStack(ctx, event, d)
	}
	deploySuccess, ok := event.Event.(*events.DeploySuccess)
	if !ok {
		return nil
	}
	return s.catalog.ApplyDeployment(ctx, event.ID, deploySuccess)
}
