package assistant

import (
	"encoding/json/v2"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
)

// A typed source outage with no operational evidence cannot support a diagnosis.
// Preserve model synthesis when other successful tools supplied partial evidence.
func onlyUnavailableJournalEvidence(state *graphExecutionState) bool {
	if len(state.lastToolResults) != 1 || !state.lastToolResults[0].journalUnavailable {
		return false
	}
	for _, call := range state.toolCalls {
		if call.Error == "" && call.Name != toolLoadName && call.Name != serviceListToolName &&
			!identityDiscoveryReceipt(state, call) {
			return false
		}
	}
	return true
}

func identityDiscoveryReceipt(state *graphExecutionState, call conversation.ToolCall) bool {
	if !state.scopeDiscoveryRequired || call.Name != deploymentListToolName {
		return false
	}
	var args map[string]any
	if json.Unmarshal([]byte(call.Arguments), &args) != nil || len(args) != 1 {
		return false
	}
	service, _ := args["service"].(string)
	return service != ""
}

// Render source coverage from tool facts so the model cannot accidentally omit it.
// Never interpolate external metadata, log text, or generated interpretations.
func (g *graph) appendEvidenceCoverage(answer string, calls []conversation.ToolCall) string {
	notes := make(map[string]string)
	for _, call := range calls {
		if call.Error != "" {
			continue
		}
		switch call.Name {
		case dockerEventListToolName:
			var page struct {
				Events     []struct{} `json:"events"`
				NextCursor string     `json:"next_cursor"`
			}
			if json.Unmarshal([]byte(call.Result), &page) == nil {
				notes[call.Name] = g.config.Localizer.Format("chat.journal_coverage", map[string]any{
					"Count": len(page.Events), "More": page.NextCursor != "",
				})
			}
		case deploymentTimelineToolName:
			var result struct {
				Completeness *deploymenttimeline.Completeness `json:"completeness"`
			}
			if json.Unmarshal([]byte(call.Result), &result) == nil && result.Completeness != nil {
				c := result.Completeness
				notes[call.Name] = g.config.Localizer.Format("chat.timeline_coverage", map[string]any{
					"Commit": c.CommitResolved, "Journal": c.JournalAvailable,
					"JournalTruncated": c.JournalTruncated, "CorrelationIncomplete": c.CorrelationIncomplete,
					"Omitted": c.OmittedEvents, "Truncated": c.Truncated,
				})
			}
		}
	}
	for _, name := range []string{dockerEventListToolName, deploymentTimelineToolName} {
		if note := notes[name]; note != "" {
			answer = strings.TrimSpace(answer) + "\n\n" + note
		}
	}
	return answer
}
