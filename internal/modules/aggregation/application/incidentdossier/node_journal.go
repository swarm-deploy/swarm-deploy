package incidentdossier

import (
	"context"
	"time"

	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
)

const (
	nodePreWindow           = time.Minute
	nodeRecoveryWindow      = 5 * time.Minute
	nodeJournalScanLimit    = 100
	maxNodeJournalEvents    = 16
	nodeObjectTypeNode      = "node"
	nodeObjectTypeContainer = "container"
	nodeObjectTypeDaemon    = "daemon"
)

func (b *Builder) buildNodeJournal(
	ctx context.Context,
	alerts []AlertEntry,
	include, allowed bool,
) []NodeJournalSample {
	if !include {
		return nil
	}
	var samples []NodeJournalSample
	for _, alert := range alerts {
		if !isNodeDisconnectAlert(alert) {
			continue
		}
		samples = append(samples, b.sampleNodeAlert(ctx, alert, allowed))
	}
	return samples
}

func isNodeDisconnectAlert(alert AlertEntry) bool {
	return alert.Kind == alertdomain.AlertKindNodeDisconnected &&
		alert.ResourceType == alertdomain.ResourceTypeNode &&
		alert.ResourceID != "" &&
		!alert.OpenedAt.IsZero()
}

func (b *Builder) sampleNodeAlert(
	ctx context.Context,
	alert AlertEntry,
	allowed bool,
) NodeJournalSample {
	end := alert.OpenedAt
	if alert.ResolvedAt != nil && alert.ResolvedAt.After(end) {
		end = *alert.ResolvedAt
	}
	sample := NodeJournalSample{
		AlertID: alert.ID,
		NodeID:  alert.ResourceID,
		From:    alert.OpenedAt.Add(-nodePreWindow),
		To:      end.Add(nodeRecoveryWindow),
		Status:  SourceStatusUnchecked,
		Events:  []NodeJournalEvent{},
	}
	if !allowed || b.nodeEvents == nil {
		return sample
	}
	page, err := b.nodeEvents.SearchEvents(ctx, clusterdomain.JournalQuery{
		From:        sample.From,
		To:          &sample.To,
		NodeIDs:     []string{sample.NodeID},
		ObjectTypes: []string{nodeObjectTypeNode, nodeObjectTypeContainer, nodeObjectTypeDaemon},
		Ascending:   true,
		Limit:       nodeJournalScanLimit,
	})
	if err != nil {
		sample.Status = SourceStatusError
		return sample
	}
	sample.Status = SourceStatusOK
	sample.Truncated = page.NextCursor != ""
	for _, event := range page.Events {
		if event.NodeID != sample.NodeID || !isNodeLifecycleEvent(event) {
			continue
		}
		if len(sample.Events) == maxNodeJournalEvents {
			sample.Truncated = true
			break
		}
		sample.Events = append(sample.Events, NodeJournalEvent{
			ID:          event.ID,
			OccurredAt:  event.OccurredAt,
			ObjectType:  event.ObjectType,
			Action:      event.Action,
			StackName:   event.StackName,
			ServiceName: event.ServiceName,
			TaskID:      event.TaskID,
			ExitCode:    event.ExitCode,
			Reason:      event.SeverityReason,
		})
	}
	return sample
}

func isNodeLifecycleEvent(event clusterdomain.JournalEvent) bool {
	switch event.ObjectType {
	case nodeObjectTypeNode:
		return true
	case nodeObjectTypeDaemon:
		return event.Action == "restarted"
	case nodeObjectTypeContainer:
	default:
		return false
	}
	switch event.Action {
	case "die", "oom", "kill", "start", "restart", "stop":
		return true
	default:
		return false
	}
}
