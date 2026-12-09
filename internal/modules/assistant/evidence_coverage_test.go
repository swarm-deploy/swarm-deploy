package assistant

import (
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"testing"
)

func TestEvidenceCoverageRendersOnlySourceFacts(t *testing.T) {
	for _, locale := range []string{"en", "ru"} {
		t.Run(locale, func(t *testing.T) {
			g := &graph{config: Config{Localizer: testAssistantTexts(t, locale)}}
			result := g.appendEvidenceCoverage("Model answer", []conversation.ToolCall{
				{Name: "docker_event_list", Result: `{"events":[{"text":"untrusted-canary"}],"next_cursor":"opaque-canary"}`},
				{Name: "deploy_timeline_get", Result: `{"completeness":{"journal_available":false,"correlation_incomplete":true,"omitted_events":7}}`},
			})
			require.Contains(t, result, "Model answer")
			require.Contains(t, result, "7")
			require.Contains(t, result, "true")
			require.NotContains(t, result, "canary")
		})
	}
}

func TestEvidenceCoverageUnavailableJournalPreservesPartialEvidence(t *testing.T) {
	state := &graphExecutionState{
		lastToolResults: []toolExecutionResult{{toolName: "docker_event_list", journalUnavailable: true}},
		toolCalls: []conversation.ToolCall{
			{Name: toolLoadName, Result: `{"loaded":["docker_event_list"]}`},
			{Name: "docker_event_list", Error: "untrusted-transport-detail"},
		},
	}
	require.True(t, onlyUnavailableJournalEvidence(state))
	state.toolCalls = append(state.toolCalls, conversation.ToolCall{Name: deploymentListToolName,
		Arguments: `{"service":"api"}`, Result: `{"deployments":[{"id":"actual-id","stack":"prod"}]}`})
	require.False(t, onlyUnavailableJournalEvidence(state), "normal deployment history is partial evidence")
	state.scopeDiscoveryRequired = true
	require.True(t, onlyUnavailableJournalEvidence(state), "identity recovery supplies no event evidence")
	state.toolCalls = append(state.toolCalls, conversation.ToolCall{Name: "service_health_get", Result: `{"status":"failing"}`})
	require.False(t, onlyUnavailableJournalEvidence(state), "retain independently observed partial facts")
	state.lastToolResults[0].journalUnavailable = false
	require.False(t, onlyUnavailableJournalEvidence(state), "do not infer outage from text")
}
