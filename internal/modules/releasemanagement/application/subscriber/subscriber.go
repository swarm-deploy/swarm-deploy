package subscriber

import (
	"context"
	"fmt"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	releasemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"go.opentelemetry.io/otel"
)

type desiredReader interface {
	// Desired loads the persisted desired snapshot for a Deployment.
	Desired(ctx context.Context, id string) (compose.File, error)
}

type projector interface {
	// Project idempotently persists one release-to-deployment observation.
	Project(ctx context.Context, projection releasemodel.Projection) (releasemodel.Release, error)
}

// Subscriber projects deployment lifecycle events into Releases.
type Subscriber struct {
	deployments desiredReader
	releases    projector
}

// NewSubscriber creates the durable Release Management projection subscriber.
func NewSubscriber(deployments desiredReader, releases projector) *Subscriber {
	return &Subscriber{deployments: deployments, releases: releases}
}

// Handle projects release metadata for only the services targeted by the Deployment.
func (s *Subscriber) Handle(ctx context.Context, envelope events.Envelope) error {
	ctx, span := otel.Tracer("github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement").
		Start(ctx, "releaseManagement.ProjectDeployment")
	defer span.End()

	deploymentID, stackName, services, recognized := deploymentReference(envelope.Event)
	if !recognized || deploymentID == "" || len(services) == 0 {
		return nil
	}
	desired, err := s.deployments.Desired(ctx, deploymentID)
	if err != nil {
		tracing.FailSpan(span, err)
		return fmt.Errorf("load desired snapshot for release projection: %w", err)
	}
	seen := make(map[string]struct{}, len(services))
	for _, service := range services {
		if _, duplicate := seen[service.Name]; duplicate {
			continue
		}
		seen[service.Name] = struct{}{}
		descriptor, exists := desired.Releases[service.Name]
		if !exists {
			continue
		}
		_, err = s.releases.Project(ctx, releasemodel.Projection{
			Release: releasemodel.Release{
				StackName: stackName, ServiceName: service.Name, Source: descriptor.Source,
				ExternalID: descriptor.ExternalID, Revision: descriptor.Revision,
				Author: descriptor.Author, Body: descriptor.Body,
			},
			DeploymentID: deploymentID,
			ObservedAt:   envelope.OccurredAt,
		})
		if err != nil {
			tracing.FailSpan(span, err)
			return fmt.Errorf("project release for service %q: %w", service.Name, err)
		}
	}
	return nil
}

func deploymentReference(event events.Event) (string, string, []compose.Service, bool) {
	switch value := event.(type) {
	case *events.DeploySuccess:
		return value.DeploymentID, value.StackName, value.Services, true
	case *events.DeployFailed:
		return value.DeploymentID, value.StackName, value.Services, true
	case *events.DeployInterrupted:
		return value.DeploymentID, value.StackName, value.Services, true
	default:
		return "", "", nil, false
	}
}
