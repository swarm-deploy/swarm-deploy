package handlers

import (
	"context"
	"errors"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
)

// GetDeploymentTimeline exposes the shared read-only timeline projection.
func (h *handler) GetDeploymentTimeline(
	ctx context.Context, params generated.GetDeploymentTimelineParams,
) (*generated.DeploymentTimelineResponse, error) {
	result, err := h.timeline.Build(ctx, params.ID)
	if errors.Is(err, deploymentstore.ErrNotFound) {
		return nil, withStatusError(http.StatusNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	// Hostnames are display enrichment, not a correlation key. Historical
	// nodes may be absent from the current snapshot; retain their immutable ID.
	nodes, _ := h.nodes.Lookup(ctx)
	completeness := result.Completeness
	response := &generated.DeploymentTimelineResponse{
		Events: make([]generated.DeploymentTimelineEvent, 0, len(result.Events)),
		Completeness: generated.DeploymentTimelineCompleteness{
			CommitResolved:        completeness.CommitResolved,
			JournalAvailable:      completeness.JournalAvailable,
			JournalTruncated:      completeness.JournalTruncated,
			CorrelationIncomplete: completeness.CorrelationIncomplete,
			OmittedEvents:         completeness.OmittedEvents,
			Truncated:             completeness.Truncated,
		},
	}
	for _, event := range result.Events {
		response.Events = append(response.Events, mapTimelineEvent(event, nodes))
	}
	return response, nil
}

func mapTimelineEvent(
	event deploymenttimeline.TimelineEvent, nodes map[string]clusterdomain.Node,
) generated.DeploymentTimelineEvent {
	result := generated.DeploymentTimelineEvent{
		ID: event.ID, OccurredAt: event.OccurredAt, Kind: string(event.Kind),
		Severity: generated.DeploymentTimelineEventSeverity(event.Severity), Title: event.Title,
	}
	if event.Attempt != nil {
		result.AttemptID = generated.NewOptString(event.Attempt.ID)
		result.AttemptNumber = generated.NewOptInt(event.Attempt.Number)
	}
	if event.Selection != nil {
		result.TargetServices = event.Selection.Targets
		result.SkippedServices = event.Selection.Skipped
	}
	if event.Stage != nil {
		result.Stage = generated.NewOptDeploymentTimelineEventStage(
			generated.DeploymentTimelineEventStage(event.Stage.Phase),
		)
		result.StageStatus = generated.NewOptDeploymentTimelineEventStageStatus(
			generated.DeploymentTimelineEventStageStatus(event.Stage.Status),
		)
	}
	if event.Service != nil {
		result.ServiceName = generated.NewOptString(event.Service.Name)
	}
	if event.Task != nil {
		result.TaskID = generated.NewOptString(event.Task.ID)
	}
	if event.Node != nil {
		result.NodeID = generated.NewOptString(event.Node.ID)
		if name := nodes[event.Node.ID].Hostname; name != "" {
			result.NodeName = generated.NewOptString(name)
		}
	}
	if event.JournalEventID != "" {
		result.JournalEventID = generated.NewOptString(event.JournalEventID)
	}
	if event.JournalReason != "" {
		result.JournalReason = generated.NewOptString(event.JournalReason)
	}
	if event.Runtime != nil {
		result.RuntimeAction = generated.NewOptString(event.Runtime.Action)
		result.ObjectType = generated.NewOptString(event.Runtime.ObjectType)
		result.ObjectID = generated.NewOptString(event.Runtime.ObjectID)
	}
	if event.Container != nil {
		result.ContainerID = generated.NewOptString(event.Container.ID)
		if event.Container.ExitCode != nil {
			result.ExitCode = generated.NewOptInt32(*event.Container.ExitCode)
		}
	}
	if event.InitJob != nil {
		result.InitJobOrdinal = generated.NewOptInt(event.InitJob.Ordinal)
		result.InitJobName = generated.NewOptString(event.InitJob.Name)
	}
	if event.Diagnostic != nil {
		result.DiagnosticCode = generated.NewOptString(event.Diagnostic.Code)
		result.DiagnosticSummary = generated.NewOptString(event.Diagnostic.Summary)
		result.DiagnosticDetail = generated.NewOptString(event.Diagnostic.Detail)
	}
	if event.Commit != nil {
		result.CommitHash = generated.NewOptString(event.Commit.Hash)
		result.CommitMessage = generated.NewOptString(event.Commit.Message)
	}
	if event.Actor != nil {
		result.Author = generated.NewOptString(event.Actor.Name)
	}
	return result
}
