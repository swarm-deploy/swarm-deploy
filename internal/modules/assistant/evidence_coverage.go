package assistant

import (
	"encoding/json/v2"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
)

// A typed source outage with no operational evidence cannot support a diagnosis.
// Preserve model synthesis when other successful tools supplied partial evidence.
func onlyUnavailableJournalEvidence(state *graphExecutionState) bool {
	if len(state.lastToolResults) != 1 || !state.lastToolResults[0].journalUnavailable {
		return false
	}
	for _, call := range state.toolCalls {
		if call.Error == "" && call.Name != toolLoadName &&
			call.Name != targetResolveToolName && call.Name != serviceListToolName {
			return false
		}
	}
	return true
}

// Render source coverage from tool facts so the model cannot accidentally omit it.
// Never interpolate external metadata, log text, or generated interpretations.
func (g *graph) appendEvidenceCoverage(answer string, calls []conversation.ToolCall) string {
	notes := make(map[string]string)
	for _, call := range calls {
		if call.Error != "" {
			continue
		}
		if key, note := g.coverageNoteForToolCall(call); key != "" && note != "" {
			notes[key] = note
		}
	}
	for _, name := range []string{dockerEventListToolName, deploymentTimelineToolName} {
		if note := notes[name]; note != "" && !strings.Contains(answer, note) {
			answer = strings.TrimSpace(answer) + "\n\n" + note
		}
	}
	return answer
}

func (g *graph) coverageNoteForToolCall(call conversation.ToolCall) (string, string) {
	switch call.Name {
	case dockerEventListToolName:
		var page struct {
			Events     []struct{} `json:"events"`
			NextCursor string     `json:"next_cursor"`
		}
		if json.Unmarshal([]byte(call.Result), &page) == nil {
			return dockerEventListToolName, g.config.Localizer.Format("chat.journal_coverage", map[string]any{
				"Count": len(page.Events), "More": page.NextCursor != "",
			})
		}
	case deploymentTimelineToolName:
		var result struct {
			Events       []deploymenttimeline.TimelineEvent `json:"events"`
			Completeness *deploymenttimeline.Completeness   `json:"completeness"`
		}
		if json.Unmarshal([]byte(call.Result), &result) == nil && result.Completeness != nil {
			_, containerEvents := tools.CountTimelineRuntimeEvents(result.Events)
			return deploymentTimelineToolName, g.formatTimelineCoverage(
				*result.Completeness, containerEvents, containerEvents,
			)
		}
	case incidentContextToolName:
		return deploymentTimelineToolName, g.dossierTimelineCoverage(call.Result)
	}
	return "", ""
}

func (g *graph) dossierTimelineCoverage(raw string) string {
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
	return g.formatTimelineCoverage(tl.Completeness, found, shown)
}

func (g *graph) formatTimelineCoverage(
	c deploymenttimeline.Completeness, containerEventsFound, containerEventsShown int,
) string {
	return g.config.Localizer.Format("chat.timeline_coverage", map[string]any{
		"Commit": c.CommitResolved, "Journal": c.JournalAvailable,
		"ContainerEvents": containerEventsFound, "ContainerEventsShown": containerEventsShown,
		"JournalTruncated": c.JournalTruncated, "CorrelationIncomplete": c.CorrelationIncomplete,
		"Omitted": c.OmittedEvents, "Truncated": c.Truncated,
	})
}
