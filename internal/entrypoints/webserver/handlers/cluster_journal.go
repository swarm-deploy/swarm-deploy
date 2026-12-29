package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
)

const defaultClusterJournalPageSize int32 = 100

// GetClusterInfo returns optional cluster UI capabilities.
func (h *handler) GetClusterInfo(context.Context) (*generated.ClusterInfo, error) {
	return &generated.ClusterInfo{JournalEnabled: h.journal != nil}, nil
}

// ListClusterJournalEvents returns one cursor-paginated Node Journal page.
func (h *handler) ListClusterJournalEvents(
	ctx context.Context,
	params generated.ListClusterJournalEventsParams,
) (generated.ListClusterJournalEventsRes, error) {
	if h.journal == nil {
		return nil, withStatusError(http.StatusNotFound, "node_journal_disabled", "node journal is not configured", nil)
	}
	page, err := h.journal.SearchEvents(ctx, clusterdomain.JournalQuery{
		From:            params.From,
		NodeIDs:         params.NodeID,
		StackNames:      params.StackName,
		ServiceNames:    params.ServiceName,
		TaskIDs:         params.TaskID,
		ObjectTypes:     params.ObjectType,
		MinimumSeverity: clusterdomain.JournalSeverity(params.MinimumSeverity.Or("")),
		Limit:           int(params.Limit.Or(defaultClusterJournalPageSize)),
		Cursor:          params.Cursor.Or(""),
	})
	if err != nil {
		return nil, clusterJournalHTTPError(err)
	}
	response := &generated.ClusterJournalEventsResponse{Events: toGeneratedClusterJournalEvents(page.Events)}
	if page.NextCursor != "" {
		response.NextCursor.SetTo(page.NextCursor)
	}
	return response, nil
}

// GetClusterJournalEvent returns one complete retained Node Journal event.
func (h *handler) GetClusterJournalEvent(
	ctx context.Context,
	params generated.GetClusterJournalEventParams,
) (generated.GetClusterJournalEventRes, error) {
	if h.journal == nil {
		return nil, withStatusError(http.StatusNotFound, "node_journal_disabled", "node journal is not configured", nil)
	}
	event, err := h.journal.GetEvent(ctx, params.ID)
	if err != nil {
		return nil, clusterJournalHTTPError(err)
	}
	result := toGeneratedClusterJournalEvent(event)
	return &result, nil
}

func clusterJournalHTTPError(err error) error {
	switch {
	case errors.Is(err, clusterdomain.ErrJournalEventNotFound):
		return withStatusError(http.StatusNotFound, "journal_event_not_found", "journal event not found", err)
	case errors.Is(err, clusterdomain.ErrJournalQueryInvalid):
		return withStatusError(http.StatusBadRequest, "invalid_argument", "invalid journal query", err)
	case errors.Is(err, clusterdomain.ErrJournalUnavailable), errors.Is(err, context.DeadlineExceeded):
		return withStatusError(http.StatusBadGateway, "node_journal_unavailable", "Node Journal is unavailable", err)
	default:
		return fmt.Errorf("read node journal: %w", err)
	}
}

func toGeneratedClusterJournalEvents(events []clusterdomain.JournalEvent) []generated.ClusterJournalEvent {
	result := make([]generated.ClusterJournalEvent, 0, len(events))
	for _, event := range events {
		result = append(result, toGeneratedClusterJournalEvent(event))
	}
	return result
}

func toGeneratedClusterJournalEvent(event clusterdomain.JournalEvent) generated.ClusterJournalEvent {
	result := generated.ClusterJournalEvent{
		ID: event.ID, ProducerID: event.ProducerID, NodeID: event.NodeID,
		Sequence:   int64(event.Sequence), //nolint:gosec // Node Journal sequences are bounded to MaxInt64-1.
		OccurredAt: event.OccurredAt, ReceivedAt: event.ReceivedAt, Source: event.Source, Scope: event.Scope,
		ObjectType: event.ObjectType, Action: event.Action, ActorID: event.ActorID, ActorName: event.ActorName,
		StackName: event.StackName, ServiceName: event.ServiceName, TaskID: event.TaskID, TaskName: event.TaskName,
		ContainerID: event.ContainerID, Image: event.Image, Attributes: event.Attributes,
		Severity: generated.ClusterJournalSeverity(event.Severity), SeverityReason: event.SeverityReason,
		Classifier: event.Classifier,
	}
	if event.ExitCode != nil {
		result.ExitCode.SetTo(*event.ExitCode)
	}
	return result
}
