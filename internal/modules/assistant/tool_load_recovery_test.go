//go:build tool_load_experiment && tool_load_recovery

package assistant

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	"go.uber.org/mock/gomock"
)

func TestToolLoadingRecoveryDoesNotFinalizeUnexecutedTerminalTool(t *testing.T) {
	executor := NewMockToolExecutor(gomock.NewController(t))
	executor.EXPECT().Definitions().Return([]routing.ToolDefinition{{
		Name: config.AssistantToolNamePostmortemGenerate, Terminal: true, TerminalOnError: true,
	}}).AnyTimes()
	g := &graph{tools: executor}
	_, _, err := g.executeToolCall(t.Context(), llm.ToolCall{Name: "postmortem_generate"}, nil, routing.ExecutionContext{})
	require.ErrorIs(t, err, errToolSchemaNotLoaded)
	assert.False(t, g.isTerminalToolResultCandidate([]toolExecutionResult{{
		toolName: "postmortem_generate", retryable: isRetryableToolError(err),
	}}))
}

func TestToolLoadingRecoveryAllowsRejectedCallAfterLoadOnly(t *testing.T) {
	state := &graphExecutionState{effectiveToolSet: map[string]struct{}{toolLoadName: {}}}
	calls := []llm.ToolCall{{Name: "git_repository_diagnostics", Arguments: `{}`}}
	assert.False(t, prepareToolBatch(state, calls))
	state.effectiveToolSet["git_repository_diagnostics"] = struct{}{}
	assert.False(t, prepareToolBatch(state, calls), "previous rejection did not execute")
	assert.True(t, prepareToolBatch(state, calls), "actual duplicate remains bounded")
}

func TestScopeRecoveryAllowsRejectedCallAfterDiscoveryOnly(t *testing.T) {
	if !experimentLoadingGuidance {
		t.Skip("scope validation requires guidance")
	}
	state := &graphExecutionState{userMessage: "api tasks", effectiveToolSet: map[string]struct{}{"service_task_list": {}},
		relevantServices: []model.Info{{Stack: "prod", Name: "api"}}}
	calls := []llm.ToolCall{{Name: "service_task_list", Arguments: `{"stack_name":"prod","service_name":"api"}`}}
	assert.False(t, prepareToolBatch(state, calls))
	state.toolCalls = []conversation.ToolCall{{Name: deploymentListToolName,
		Arguments: `{"service":"api"}`, Result: `{"deployments":[{"stack":"prod"}]}`}}
	assert.False(t, prepareToolBatch(state, calls), "rejected scope did not execute")
	assert.True(t, prepareToolBatch(state, calls), "actual duplicate remains bounded")
}
