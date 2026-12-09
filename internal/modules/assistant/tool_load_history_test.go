//go:build tool_load_experiment

package assistant

import (
	"encoding/json/v2"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"go.uber.org/mock/gomock"
	"strconv"
	"strings"
	"testing"
)

func TestToolLoadingHistoryPreservesCursor(t *testing.T) {
	raw := `{"deployments":[{"id":"latest-id","stack":"demo","commit":"exact-commit","diagnostic":"` + strings.Repeat("details", 200) + `"}],"next_cursor":"opaque-cursor"}`
	compact := compactPriorToolResult("deployment_list", raw)
	var value map[string]any
	require.NoError(t, json.Unmarshal([]byte(compact), &value))
	require.Equal(t, "opaque-cursor", value["next_cursor"])
	require.Contains(t, compact, "latest-id")
	evidence := formatPriorToolEvidence([]conversation.ToolCall{
		{Name: toolLoadName, Result: `{"loaded":["deployment_list"]}`},
		{Name: "deployment_list", Result: raw},
	}, nil)
	require.NotContains(t, evidence, toolLoadName)
	require.Contains(t, evidence, "opaque-cursor")
}

func TestToolLoadingHistoryPreservesExactConfigurationBeforeVerboseDiagnostics(t *testing.T) {
	for _, configuration := range []string{"services:\n  api:\n    image: app:1\n", strings.Repeat("large", 500)} {
		raw, err := json.Marshal(map[string]any{"deployment": map[string]any{
			"id": "previous", "stack": "demo", "commit": "immutable", "configuration_yaml": configuration,
			"diagnostic": strings.Repeat("unrelated detail", 500),
		}})
		require.NoError(t, err)
		compact := compactPriorToolResult("deployment_get", string(raw))
		var payload map[string]map[string]any
		require.NoError(t, json.Unmarshal([]byte(compact), &payload))
		detail := payload["deployment"]
		require.Equal(t, "previous", detail["id"])
		require.NotContains(t, detail, "diagnostic")
		if len(configuration) < maxHistoryToolResultChars {
			require.Equal(t, configuration, detail["configuration_yaml"])
		} else {
			require.NotContains(t, detail, "configuration_yaml")
			require.Contains(t, detail["configuration_omitted"], "Read deployment_get")
		}
	}
}

func TestToolLoadingRejectsExpandedMutationTarget(t *testing.T) {
	if !experimentLoadingGuidance {
		t.Skip("requires guidance variant")
	}
	executor := NewMockToolExecutor(gomock.NewController(t))
	executor.EXPECT().Definitions().Return([]routing.ToolDefinition{{Name: config.AssistantToolNameServiceReplicasSet, Writable: true}}).AnyTimes()
	g := &graph{tools: executor}
	state := &graphExecutionState{userMessage: "Scale api to 2", effectiveToolSet: map[string]struct{}{operationPrepareName: {}}}
	_, _, err := g.prepareLoadedOperation(t.Context(), state, llm.ToolCall{Arguments: `{"type":"service_replicas_set","target":"prod/api","replicas":2}`}, 1)
	require.ErrorContains(t, err, "copied literally")
	require.Empty(t, state.terminalTool)
}

func TestToolLoadingPrerequisitesRespectAllowlist(t *testing.T) {
	if !experimentLoadingGuidance {
		t.Skip("requires guidance variant")
	}
	for _, allowed := range []bool{false, true} {
		t.Run(strconv.FormatBool(allowed), func(t *testing.T) {
			executor := NewMockToolExecutor(gomock.NewController(t))
			executor.EXPECT().Definitions().Return([]routing.ToolDefinition{
				{Name: config.AssistantToolNameAlertList}, {Name: config.AssistantToolNameAlertGet},
				{Name: config.AssistantToolNameDeploymentGet},
				{Name: config.AssistantToolNamePostmortemGenerate, Terminal: true},
			}).AnyTimes()
			g := &graph{tools: executor, allowedToolSet: map[string]struct{}{"alert_list": {}}}
			if allowed {
				g.allowedToolSet["deployment_get"] = struct{}{}
				g.allowedToolSet["postmortem_generate"] = struct{}{}
			}
			state := &graphExecutionState{effectiveToolSet: map[string]struct{}{toolLoadName: {}}}
			_, err := g.executeToolLoad(state, `{"names":["alert_list"]}`)
			require.NoError(t, err)
			_, loaded := state.effectiveToolSet["deployment_get"]
			require.Equal(t, allowed, loaded)
			_, postmortemLoaded := state.effectiveToolSet["postmortem_generate"]
			require.Equal(t, allowed, postmortemLoaded)
			require.NotContains(t, state.effectiveToolSet, "alert_get")
		})
	}
}

func TestToolLoadingHistoryDoesNotPromoteGeneratedClaimsToEvidence(t *testing.T) {
	if !experimentLoadingGuidance {
		t.Skip("requires guidance variant")
	}
	turn := conversation.Turn{Role: "assistant", Content: "Invented configuration: revision-1", ToolCalls: []conversation.ToolCall{
		{Name: "deployment_list", Result: `{"deployments":[{"id":"actual-prior-id","stack":"demo","commit":"actual-commit"}]}`},
	}}
	message := historyMessageForModel(turn, nil)
	require.NotContains(t, message.Content, "revision-1")
	require.Contains(t, message.Content, "actual-prior-id")
	require.Contains(t, message.Content, "Read the source again")
	require.Equal(t, "Invented configuration: revision-1", turn.Content, "stored user-visible conversation is unchanged")
	plain := conversation.Turn{Role: "assistant", Content: "A conceptual answer without runtime evidence"}
	require.Equal(t, plain.Content, historyMessageForModel(plain, nil).Content)
}
