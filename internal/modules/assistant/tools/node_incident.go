package tools

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
)

const (
	nodeRecoveryWindow    = 5 * time.Minute
	maxNodeIncidentEvents = 16
)

type nodeIncidentContext struct {
	incidentdossier.Dossier
	// NodeJournal contains observations near the alert, without attributing causality.
	NodeJournal nodeIncidentEvents `json:"node_journal"`
}

type nodeIncidentEvents struct {
	// NodeID scopes all events to the affected node.
	NodeID string `json:"node_id"`
	// From is the inclusive start of the search.
	From time.Time `json:"from"`
	// To includes a grace period for replacements after recovery.
	To time.Time `json:"to"`
	// Status distinguishes an empty successful read from a skipped or failed query.
	Status incidentdossier.SourceStatus `json:"status"`
	// Truncated indicates additional events beyond the scan or response limit.
	Truncated bool `json:"truncated"`
	// Events contains node events and container lifecycle observations in time order.
	Events []nodeIncidentEvent `json:"events"`
}

type nodeIncidentEvent struct {
	// ID supports follow-up with docker_event_get.
	ID string `json:"id"`
	// OccurredAt is the event source time.
	OccurredAt time.Time `json:"occurred_at"`
	// ObjectType distinguishes node and container actions.
	ObjectType string `json:"object_type"`
	// Action is the observed Docker action.
	Action string `json:"action"`
	// ServiceName is the full Swarm service name when known.
	ServiceName string `json:"service_name,omitempty"`
	// TaskID identifies an individual Swarm task when available.
	TaskID string `json:"task_id,omitempty"`
	// ExitCode is reported by Docker for container exits.
	ExitCode *int32 `json:"exit_code,omitempty"`
	// Reason is the journal classifier's technical reason.
	Reason string `json:"reason,omitempty"`
}

func isNodeDisconnect(alert incidentdossier.AlertEntry) bool {
	return alert.Kind == alertdomain.AlertKindNodeDisconnected && alert.ResourceType == alertdomain.ResourceTypeNode &&
		alert.ResourceID != "" && !alert.OpenedAt.IsZero()
}

func (g *IncidentContextGet) nodeEvents(ctx context.Context, alert incidentdossier.AlertEntry) nodeIncidentEvents {
	end := alert.OpenedAt
	if alert.ResolvedAt != nil && alert.ResolvedAt.After(end) {
		end = *alert.ResolvedAt
	}
	result := nodeIncidentEvents{
		NodeID: alert.ResourceID, From: alert.OpenedAt.Add(-time.Minute), To: end.Add(nodeRecoveryWindow),
		Status: incidentdossier.SourceStatusUnchecked, Events: []nodeIncidentEvent{},
	}
	if g.journal == nil {
		return result
	}
	page, err := g.journal.SearchEvents(ctx, clusterdomain.JournalQuery{
		From: result.From, To: &result.To, NodeIDs: []string{result.NodeID},
		ObjectTypes: []string{"node", "container"}, Ascending: true, Limit: maxDockerEventLimit,
	})
	if err != nil {
		result.Status = incidentdossier.SourceStatusError
		return result
	}
	result.Status = incidentdossier.SourceStatusOK
	result.Truncated = page.NextCursor != ""
	for _, event := range page.Events {
		if !nodeLifecycleEvent(event) {
			continue
		}
		if len(result.Events) == maxNodeIncidentEvents {
			result.Truncated = true
			break
		}
		result.Events = append(result.Events, nodeIncidentEvent{
			ID: event.ID, OccurredAt: event.OccurredAt, ObjectType: event.ObjectType, Action: event.Action,
			ServiceName: event.ServiceName, TaskID: event.TaskID, ExitCode: event.ExitCode, Reason: event.SeverityReason,
		})
	}
	return result
}

func nodeLifecycleEvent(event clusterdomain.JournalEvent) bool {
	if event.ObjectType == "node" {
		return true
	}
	switch event.Action {
	case "die", "oom", "kill", "start", "restart", "stop":
		return true
	}
	return false
}
