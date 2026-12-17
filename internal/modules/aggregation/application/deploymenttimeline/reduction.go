package deploymenttimeline

import (
	"cmp"
	"slices"
)

const (
	commitOrder = iota
	attemptStartOrder
	jobStartOrder
	stageFinishOrder
	stageStartOrder
	runtimeOrder
	jobFinishOrder
	attemptFinishOrder
)

func orderAndDeduplicate(events []TimelineEvent) []TimelineEvent {
	slices.SortFunc(events, func(a, b TimelineEvent) int {
		if order := a.OccurredAt.Compare(b.OccurredAt); order != 0 {
			return order
		}
		if order := cmp.Compare(eventRank(a.Kind), eventRank(b.Kind)); order != 0 {
			return order
		}
		if order := cmp.Compare(a.ID, b.ID); order != 0 {
			return order
		}
		// Duplicated evidence picks a stable retained source reference.
		if a.JournalEventID == "" && b.JournalEventID != "" {
			return 1
		}
		if b.JournalEventID == "" && a.JournalEventID != "" {
			return -1
		}
		if order := cmp.Compare(a.JournalEventID, b.JournalEventID); order != 0 {
			return order
		}
		return cmp.Compare(a.JournalReason, b.JournalReason)
	})
	seen := make(map[string]bool, len(events))
	return slices.DeleteFunc(events, func(event TimelineEvent) bool {
		duplicate := seen[event.ID]
		seen[event.ID] = true
		return duplicate
	})
}

func eventRank(kind EventKind) int {
	switch kind {
	case CommitCreated:
		return commitOrder
	case AttemptStarted:
		return attemptStartOrder
	case InitJobStarted:
		return jobStartOrder
	case StageFinished:
		return stageFinishOrder
	case StageStarted:
		return stageStartOrder
	case InitJobSucceeded, InitJobFailed, InitJobInterrupted:
		return jobFinishOrder
	case AttemptSucceeded, AttemptFailed, AttemptInterrupted:
		return attemptFinishOrder
	case ServiceUpdated, TaskCreated, TaskStarted, TaskFailed, TaskRejected,
		ContainerStarted, ContainerExited, RuntimeError:
		return runtimeOrder
	}
	return runtimeOrder
}

const maxTimelineEvents = 100

const (
	lifecyclePriority = iota
	transitionPriority
	runtimePriority
)

// reduce retains every observed failure. The target size is deliberately soft when
// failures alone exceed it; commit identity is always retained for source context.
func reduce(events []TimelineEvent, completeness *Completeness) []TimelineEvent {
	events = orderAndDeduplicate(events)
	completeness.Truncated = completeness.JournalTruncated
	if len(events) <= maxTimelineEvents {
		return events
	}
	kept := make(map[string]bool, maxTimelineEvents)
	for _, event := range events {
		if isFailure(event) || event.Kind == CommitCreated {
			kept[event.ID] = true
		}
	}
	// Prefer persisted causal anchors, then service changes and exits, then ordinary runtime activity.
	for _, priority := range []int{lifecyclePriority, transitionPriority, runtimePriority} {
		for _, event := range events {
			if len(kept) >= maxTimelineEvents {
				break
			}
			if retentionPriority(event) == priority {
				kept[event.ID] = true
			}
		}
	}
	originalCount := len(events)
	result := slices.DeleteFunc(events, func(event TimelineEvent) bool { return !kept[event.ID] })
	completeness.OmittedEvents = originalCount - len(result)
	completeness.Truncated = completeness.Truncated || completeness.OmittedEvents > 0
	return result
}

func isFailure(event TimelineEvent) bool {
	return event.Severity == Error || event.Severity == Critical
}

func retentionPriority(event TimelineEvent) int {
	if event.Runtime == nil {
		return lifecyclePriority
	}
	if event.Kind == ServiceUpdated || event.Kind == ContainerExited {
		return transitionPriority
	}
	return runtimePriority
}
