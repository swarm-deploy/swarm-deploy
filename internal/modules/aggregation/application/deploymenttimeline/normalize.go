package deploymenttimeline

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
)

const maxTextChars = 512

func normalize(source clusterdomain.JournalEvent, attempt deploymentmodel.Attempt) (TimelineEvent, bool) {
	kind := runtimeKind(source)
	severity := runtimeSeverity(source)
	if kind == "" {
		if severity != Error && severity != Critical {
			return TimelineEvent{}, false
		}
		kind = RuntimeError
	}
	event := TimelineEvent{OccurredAt: source.OccurredAt, Kind: kind, Severity: severity,
		Runtime: &RuntimeRef{ObjectType: safeText(source.ObjectType), ObjectID: safeText(source.ActorID),
			Action: safeText(source.Action)},
		Attempt: &AttemptRef{ID: safeText(attempt.ID), Number: attempt.Number},
		Service: &ServiceRef{Name: safeText(source.ServiceName)}, Title: strings.ReplaceAll(string(kind), "_", " ")}
	if source.ObjectType == "task" && source.TaskID == "" {
		source.TaskID = source.ActorID
	}
	if source.ObjectType == "container" && source.ContainerID == "" {
		source.ContainerID = source.ActorID
	}
	if source.TaskID != "" {
		event.Task = &TaskRef{ID: safeText(source.TaskID)}
	}
	if source.NodeID != "" {
		event.Node = &NodeRef{ID: safeText(source.NodeID)}
	}
	if source.ContainerID != "" || source.ExitCode != nil {
		event.Container = &ContainerRef{ID: safeText(source.ContainerID), ExitCode: source.ExitCode}
	}
	event.Change = runtimeChange(source)
	if severity == Error || severity == Critical {
		event.Diagnostic = &Diagnostic{Code: safeText(source.SeverityReason), Summary: event.Title}
	}
	// Source IDs can differ for duplicate retained records. Hash only normalized evidence.
	event.ID = "journal:" + evidenceHash(event)
	// Reference and display metadata must not change normalized identity.
	event.JournalEventID = safeText(source.ID)
	event.JournalReason = safeText(source.SeverityReason)
	return event, true
}

func runtimeKind(source clusterdomain.JournalEvent) EventKind {
	switch source.ObjectType {
	case "service":
		if source.Action == "update" {
			return ServiceUpdated
		}
	case "task":
		action := source.Action
		if action == "update" {
			action = source.Attributes["state_new"]
		}
		switch action {
		case "create", "created", "new":
			return TaskCreated
		case "start", "started", "running":
			return TaskStarted
		case "fail", "failed":
			return TaskFailed
		case "reject", "rejected":
			return TaskRejected
		}
	case "container":
		switch source.Action {
		case "start":
			return ContainerStarted
		case "die", "exit":
			return ContainerExited
		}
	}
	return ""
}

func runtimeSeverity(source clusterdomain.JournalEvent) Severity {
	if source.Severity == clusterdomain.JournalSeverityCritical {
		return Critical
	}
	if source.Severity == clusterdomain.JournalSeverityError || runtimeKind(source) == TaskFailed ||
		runtimeKind(source) == TaskRejected || (source.ExitCode != nil && *source.ExitCode != 0) {
		return Error
	}
	if source.Severity == clusterdomain.JournalSeverityWarning {
		return Warning
	}
	return Info
}

func runtimeChange(source clusterdomain.JournalEvent) *Change {
	change := Change{Image: attributeChange(source.Attributes, "image"),
		Replicas: attributeChange(source.Attributes, "replicas"),
		State:    attributeChange(source.Attributes, "update_state")}
	if change.State == nil {
		change.State = attributeChange(source.Attributes, "state")
	}
	if change.Image == nil && change.Replicas == nil && change.State == nil {
		return nil
	}
	return &change
}

func attributeChange(attributes map[string]string, prefix string) *ValueChange {
	from, hasFrom := attributes[prefix+"_old"]
	to, hasTo := attributes[prefix+"_new"]
	if !hasFrom && !hasTo {
		return nil
	}
	return &ValueChange{From: safeText(from), To: safeText(to)}
}

func evidenceHash(event TimelineEvent) string {
	// This DTO contains only JSON-compatible scalar fields. ID is unset before hashing.
	encoded, _ := json.Marshal(event)
	return fmt.Sprintf("%x", sha256.Sum256(encoded))
}

func safeText(value string) string {
	value = faults.SafeDiagnostic(errors.New(value))
	runes := []rune(value)
	if len(runes) > maxTextChars {
		return string(runes[:maxTextChars]) + "…"
	}
	return value
}

func safeTexts(values []string) []string {
	if values == nil {
		return nil
	}
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = safeText(value)
	}
	return result
}
