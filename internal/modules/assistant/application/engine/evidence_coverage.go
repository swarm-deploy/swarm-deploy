package engine

import (
	"encoding/json/v2"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/operations"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
)

const (
	nodeJournalCoverageKey       = "node_journal"
	minAmbiguousSelectionTargets = 2
	targetStatusAmbiguous        = "ambiguous"
)

// A typed source outage with no operational evidence cannot support a diagnosis.
// Preserve model synthesis when other successful tools supplied partial evidence.
func onlyUnavailableJournalEvidence(state *executionState) bool {
	if len(state.lastToolResults) != 1 || !state.lastToolResults[0].journalUnavailable {
		return false
	}
	targetResolveTool := string(config.AssistantToolNameTargetResolve)
	serviceListTool := string(config.AssistantToolNameServiceList)
	for _, call := range state.toolCalls {
		if call.Error == "" && call.Name != ToolLoadToolName &&
			call.Name != targetResolveTool && call.Name != serviceListTool {
			return false
		}
	}
	return true
}

// Render source coverage from tool facts so the model cannot accidentally omit it.
// Never interpolate external metadata, log text, or generated interpretations.
func (e *Engine) appendEvidenceCoverage(answer string, calls []domain.ToolCall) string {
	notes := make(map[string]string)
	for _, call := range calls {
		if call.Error != "" {
			continue
		}
		if key, note := e.coverageNoteForToolCall(call); key != "" && note != "" {
			notes[key] = note
		}
	}
	if note := e.nodeJournalCoverageNote(calls); note != "" {
		notes[nodeJournalCoverageKey] = note
	}
	order := []string{
		string(config.AssistantToolNameDockerEventList),
		string(config.AssistantToolNameDeployTimelineGet),
		nodeJournalCoverageKey,
	}
	for _, name := range order {
		if note := notes[name]; note != "" && !strings.Contains(answer, note) {
			answer = strings.TrimSpace(answer) + "\n\n" + note
		}
	}
	return answer
}

func (e *Engine) nodeJournalCoverageNote(calls []domain.ToolCall) string {
	incidentTool := string(config.AssistantToolNameIncidentContextGet)
	byAlert := make(map[string]incidentdossier.NodeJournalSample)
	for _, call := range calls {
		if call.Error != "" || call.Name != incidentTool {
			continue
		}
		var dossier incidentdossier.Dossier
		if json.Unmarshal([]byte(call.Result), &dossier) != nil {
			continue
		}
		for _, sample := range dossier.NodeJournal {
			key := sample.AlertID
			if key == "" {
				key = sample.NodeID
			}
			byAlert[key] = sample
		}
	}
	if len(byAlert) == 0 {
		return ""
	}
	var okCount, errCount, uncheckedCount, eventCount int
	truncated := false
	for _, sample := range byAlert {
		eventCount += len(sample.Events)
		truncated = truncated || sample.Truncated
		switch sample.Status {
		case incidentdossier.SourceStatusOK:
			okCount++
		case incidentdossier.SourceStatusError:
			errCount++
		case incidentdossier.SourceStatusUnchecked, incidentdossier.SourceStatusPartial:
			uncheckedCount++
		}
	}
	return e.config.Localizer.Format("chat.node_journal_coverage", map[string]any{
		"Alerts": len(byAlert), "OK": okCount, "Errors": errCount,
		"Unchecked": uncheckedCount, "Events": eventCount, "Truncated": truncated,
	})
}

func (e *Engine) coverageNoteForToolCall(call domain.ToolCall) (string, string) {
	dockerEventTool := string(config.AssistantToolNameDockerEventList)
	timelineTool := string(config.AssistantToolNameDeployTimelineGet)
	incidentTool := string(config.AssistantToolNameIncidentContextGet)

	switch call.Name {
	case dockerEventTool:
		var page struct {
			Events     []struct{} `json:"events"`
			NextCursor string     `json:"next_cursor"`
		}
		if json.Unmarshal([]byte(call.Result), &page) == nil {
			return dockerEventTool, e.config.Localizer.Format("chat.journal_coverage", map[string]any{
				"Count": len(page.Events), "More": page.NextCursor != "",
			})
		}
	case timelineTool:
		var result struct {
			Events       []deploymenttimeline.TimelineEvent `json:"events"`
			Completeness *deploymenttimeline.Completeness   `json:"completeness"`
		}
		if json.Unmarshal([]byte(call.Result), &result) == nil && result.Completeness != nil {
			_, containerEvents := tools.CountTimelineRuntimeEvents(result.Events)
			return timelineTool, e.formatTimelineCoverage(
				*result.Completeness, containerEvents, containerEvents,
			)
		}
	case incidentTool:
		return timelineTool, e.dossierTimelineCoverage(call.Result)
	}
	return "", ""
}

func (e *Engine) dossierTimelineCoverage(raw string) string {
	var dossier incidentdossier.Dossier
	if json.Unmarshal([]byte(raw), &dossier) != nil || len(dossier.Timelines) == 0 {
		return ""
	}
	tl := dossier.Timelines[0]
	found := tl.ContainerEventsFound
	shown := tl.ContainerEventsShown
	if found == 0 && shown == 0 && len(tl.Events) > 0 {
		_, counted := tools.CountTimelineRuntimeEvents(tl.Events)
		found, shown = counted, counted
	}
	return e.formatTimelineCoverage(tl.Completeness, found, shown)
}

func (e *Engine) formatTimelineCoverage(
	c deploymenttimeline.Completeness, containerEventsFound, containerEventsShown int,
) string {
	return e.config.Localizer.Format("chat.timeline_coverage", map[string]any{
		"Commit": c.CommitResolved, "Journal": c.JournalAvailable,
		"ContainerEvents": containerEventsFound, "ContainerEventsShown": containerEventsShown,
		"JournalTruncated": c.JournalTruncated, "CorrelationIncomplete": c.CorrelationIncomplete,
		"Omitted": c.OmittedEvents, "Truncated": c.Truncated,
	})
}

func readOnlyAmbiguousSelection(results []toolExecutionResult) *domain.Selection {
	if len(results) != 1 {
		return nil
	}
	last := results[0]
	if len(last.ambiguousTargets) >= minAmbiguousSelectionTargets {
		return operations.ServiceTargetSelection(last.ambiguousTargets)
	}
	if last.toolName != string(config.AssistantToolNameTargetResolve) || !last.success {
		return nil
	}
	targets := parseAmbiguousTargetResolve(last.content)
	if len(targets) < minAmbiguousSelectionTargets {
		return nil
	}
	return operations.ServiceTargetSelection(targets)
}

func parseAmbiguousTargetResolve(raw string) []string {
	var payload struct {
		Status     string `json:"status"`
		Candidates []struct {
			Stack    string `json:"stack"`
			Service  string `json:"service"`
			FullName string `json:"full_name"`
		} `json:"candidates"`
	}
	if json.Unmarshal([]byte(raw), &payload) != nil || payload.Status != targetStatusAmbiguous {
		return nil
	}
	targets := make([]string, 0, len(payload.Candidates))
	for _, item := range payload.Candidates {
		target := formatCandidateTarget(item.Stack, item.Service, item.FullName)
		if target != "" && !slices.Contains(targets, target) {
			targets = append(targets, target)
		}
	}
	return targets
}

func formatCandidateTarget(stack, service, fullName string) string {
	stack = strings.TrimSpace(stack)
	service = strings.TrimSpace(service)
	if stack != "" && service != "" {
		return stack + "/" + service
	}
	if service != "" {
		return service
	}
	return strings.TrimSpace(fullName)
}

// Keep only transient counters. Applications may use arbitrary strings for
// service names or exception messages, so no result text enters the footer.
type traceCoverage struct {
	reads, failures, partial, unknown, truncated int
}

func (c *traceCoverage) observe(content string, err error) {
	if err != nil {
		c.failures++
		return
	}
	c.reads++
	var facts struct {
		Completeness string   `json:"completeness"`
		Truncated    bool     `json:"truncated"`
		Missing      []string `json:"missing_span_ids"`
	}
	if json.Unmarshal([]byte(content), &facts) != nil {
		c.unknown++
		return
	}
	if facts.Truncated {
		c.truncated++
	}
	switch {
	case strings.EqualFold(facts.Completeness, "partial") || len(facts.Missing) > 0:
		c.partial++
	case !strings.EqualFold(facts.Completeness, "complete"):
		c.unknown++
	}
}

func (e *Engine) appendTraceCoverage(answer string, c traceCoverage) string {
	if c.reads+c.failures == 0 {
		return answer
	}
	note := e.config.Localizer.Format("chat.trace_coverage", map[string]any{
		"OK": c.reads, "Errors": c.failures, "Partial": c.partial, "Unknown": c.unknown, "Truncated": c.truncated,
	})
	return strings.TrimSpace(answer) + "\n\n" + note
}
