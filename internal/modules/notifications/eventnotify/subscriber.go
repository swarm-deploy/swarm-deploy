package eventnotify

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/notifications/actions"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/notifications/notifiers"
)

const maxNotificationReleaseBodyRunes = 512

// DesiredReader loads persisted deployment snapshots for release enrichment.
type DesiredReader interface {
	// Desired loads the safe desired snapshot for a Deployment.
	Desired(ctx context.Context, id string) (compose.File, error)
}

type Subscriber struct {
	notifier      notifiers.Notifier
	actionBuilder actions.Builder
	deployments   DesiredReader
}

func NewSubscriber(
	notifier notifiers.Notifier, actionBuilder actions.Builder, deployments ...DesiredReader,
) *Subscriber {
	subscriber := &Subscriber{notifier: notifier, actionBuilder: actionBuilder}
	if len(deployments) > 0 {
		subscriber.deployments = deployments[0]
	}
	return subscriber
}

func (s *Subscriber) Name() string {
	return s.notifier.Name()
}

func (s *Subscriber) Handle(ctx context.Context, envelope events.Envelope) error {
	if success, ok := envelope.Event.(*events.DeploySuccess); ok && len(success.Services) == 0 {
		// An Attempt without targets only prunes; ServicePruned reports each removal.
		return nil
	}
	payload, err := notificationPayload(envelope)
	if err != nil {
		return fmt.Errorf("build notification payload: %w", err)
	}
	if success, ok := envelope.Event.(*events.DeploySuccess); ok && s.deployments != nil {
		payload, err = s.enrichDeployment(ctx, success, payload)
		if err != nil {
			return fmt.Errorf("enrich deployment notification: %w", err)
		}
	}
	message := notifiers.Message{Payload: payload}
	if deployment, ok := payload.(DeploymentPayload); ok {
		message.Actions = s.actionBuilder.Deployment(deployment.DeploymentID)
	}
	_, err = s.notifier.Notify(ctx, message)
	return err
}

func (s *Subscriber) enrichDeployment(
	ctx context.Context,
	event *events.DeploySuccess,
	payload any,
) (DeploymentPayload, error) {
	result, ok := payload.(DeploymentPayload)
	if !ok || event.DeploymentID == "" {
		return result, nil
	}
	desired, err := s.deployments.Desired(ctx, event.DeploymentID)
	if err != nil {
		return DeploymentPayload{}, err
	}
	seen := make(map[string]struct{}, len(event.Services))
	for _, service := range event.Services {
		if _, duplicate := seen[service.Name]; duplicate {
			continue
		}
		seen[service.Name] = struct{}{}
		descriptor, exists := desired.Releases[service.Name]
		if !exists {
			continue
		}
		result.Releases = append(result.Releases, DeploymentRelease{
			ServiceName: service.Name,
			Author:      descriptor.Author,
			Body:        releaseBodyExcerpt(descriptor.Body),
		})
	}
	return result, nil
}

func releaseBodyExcerpt(body string) string {
	if utf8.RuneCountInString(body) <= maxNotificationReleaseBodyRunes {
		return body
	}
	runes := []rune(body)
	return string(runes[:maxNotificationReleaseBodyRunes-1]) + "…"
}
