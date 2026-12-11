package assistant

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"go.uber.org/mock/gomock"
)

func TestToolLoadingModelReceivesReadOnlyAccessBeforeTargetClarification(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		t.Run(strconv.FormatBool(readOnly), func(t *testing.T) {
			g := &graph{config: Config{Localizer: testAssistantTexts(t, "en")}}
			state := &graphExecutionState{readOnly: readOnly, userMessage: "Scale api to 2"}
			_, err := g.prepareNode(state)(t.Context(), nil)
			require.NoError(t, err)
			require.NotEmpty(t, state.modelMessages)
			assert.Equal(t, "system", state.modelMessages[0].Role)
			assert.Equal(t, readOnly, strings.Contains(state.modelMessages[0].Content, "this chat is READ-ONLY"))
		})
	}
}

func TestToolLoadingReadOnlyCatalogDoesNotOfferOperationPreparation(t *testing.T) {
	executor := NewMockToolExecutor(gomock.NewController(t))
	executor.EXPECT().Definitions().Return([]routing.ToolDefinition{
		{Name: config.AssistantToolNameServiceList},
		{Name: config.AssistantToolNameServiceReplicasSet, Writable: true},
	}).AnyTimes()
	g := &graph{tools: executor}
	state := &graphExecutionState{readOnly: true}
	g.initializeToolLoading(state)
	assert.NotContains(t, state.toolCatalog, "operation_prepare: Prepare")
	_, err := g.executeToolLoad(state, `{"names":["operation_prepare"]}`)
	require.ErrorContains(t, err, "unavailable or disallowed")
	_, err = g.executeToolLoad(state, `{"names":["service_list"]}`)
	require.NoError(t, err)
	assert.Contains(t, state.effectiveToolSet, "service_list")
	assert.NotContains(t, state.effectiveToolSet, operationPrepareName)
}

func TestToolLoadingPreservesExecutionBoundary(t *testing.T) {
	for _, test := range []struct {
		name      string
		arguments string
		wantError bool
	}{
		{"batch", `{"names":["service_list","service_spec_get"]}`, false},
		{"writable", `{"names":["service_replicas_set"]}`, true},
		{"unknown atomic batch", `{"names":["service_list","no_such_tool"]}`, true},
		{"empty", `{"names":[]}`, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			executor := NewMockToolExecutor(gomock.NewController(t))
			executor.EXPECT().Definitions().Return([]routing.ToolDefinition{
				{Name: config.AssistantToolNameServiceList, Description: "List services", ParametersJSONSchema: map[string]any{"type": "object"}},
				{Name: config.AssistantToolNameServiceSpecGet, Description: "Read spec", ParametersJSONSchema: map[string]any{"type": "object"}},
				{Name: config.AssistantToolNameServiceReplicasSet, Writable: true},
			}).AnyTimes()
			g := &graph{tools: executor}
			state := &graphExecutionState{effectiveToolSet: map[string]struct{}{toolLoadName: {}}}
			result, err := g.executeToolLoad(state, test.arguments)
			if test.wantError {
				require.Error(t, err)
				assert.Len(t, state.effectiveToolSet, 1, "invalid batch must not partially load")
				return
			}
			require.NoError(t, err)
			assert.NotContains(t, result, "properties")
			assert.NotContains(t, result, "description")
			again, err := g.executeToolLoad(state, test.arguments)
			require.NoError(t, err)
			assert.Equal(t, result, again)
			assert.Len(t, state.effectiveToolSet, 3)
			_, _, err = g.executeToolCall(t.Context(), llm.ToolCall{Name: "service_replicas_set"}, map[string]struct{}{"service_replicas_set": {}}, routing.ExecutionContext{})
			require.ErrorContains(t, err, "deterministic confirmation")
		})
	}
}

func TestToolLoadingEnforcesAllowlist(t *testing.T) {
	executor := NewMockToolExecutor(gomock.NewController(t))
	executor.EXPECT().Definitions().Return([]routing.ToolDefinition{
		{Name: config.AssistantToolNameServiceList}, {Name: config.AssistantToolNameServiceSpecGet},
	}).AnyTimes()
	g := &graph{tools: executor, allowedToolSet: map[string]struct{}{"service_list": {}}}
	_, err := g.executeToolLoad(&graphExecutionState{effectiveToolSet: map[string]struct{}{}}, `{"names":["service_spec_get"]}`)
	require.ErrorContains(t, err, "disallowed")
}

func TestToolLoadingOperationUsesPendingConfirmation(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		t.Run(map[bool]string{false: "writable", true: "read only"}[readOnly], func(t *testing.T) {
			ctrl := gomock.NewController(t)
			executor := NewMockToolExecutor(ctrl)
			executor.EXPECT().Definitions().Return([]routing.ToolDefinition{{Name: config.AssistantToolNameServiceReplicasSet, Writable: true}}).AnyTimes()
			cfg := Config{Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, ModelName: "unused", ConversationInMemoryTTL: time.Hour}
			flow := newOperationFlow(cfg, llm.NewMockCompleter(ctrl), serviceStore(t, []servicedomain.Info{{Stack: "test", Name: "api"}}), executor, guard.NewInjectionChecker(), nil)
			turn := flow.beginTurn("load-test")
			g := &graph{config: cfg, tools: executor, operations: flow}
			state := &graphExecutionState{userMessage: "Scale test/api to 2", readOnly: readOnly, operationTurn: turn, effectiveToolSet: map[string]struct{}{operationPrepareName: {}}}
			_, _, err := g.prepareLoadedOperation(t.Context(), state, llm.ToolCall{Name: operationPrepareName, Arguments: `{"type":"service_replicas_set","target":"test/api","replicas":2}`}, 1)
			require.NoError(t, err)
			turn.publish()
			op, exists := flow.pending.get("load-test")
			if readOnly {
				assert.False(t, exists)
				require.NotNil(t, turn.blocked)
				return
			}
			require.True(t, exists)
			assert.Equal(t, OperationServiceReplicasSet, op.Type)
			assert.Equal(t, PendingOperationConfirmation, op.Stage)
			require.NotNil(t, op.Replicas)
			assert.EqualValues(t, 2, *op.Replicas)
			cancel := flow.beginTurn("load-test")
			handled, _, _, err := cancel.handlePendingOperation(t.Context(), "cancel")
			require.NoError(t, err)
			assert.True(t, handled)
			cancel.publish()
			_, exists = flow.pending.get("load-test")
			assert.False(t, exists)
		})
	}
}

func TestReadOnlyRefusalIsNotAnOperation(t *testing.T) {
	g := &graph{config: Config{Localizer: testAssistantTexts(t, "en")}}
	state := &graphExecutionState{operationTurn: &operationTurn{}, readOnly: true}
	_, _, err := g.reportBlockedOperation(state, `{"type":"service_restart_trigger"}`, 1)
	require.NoError(t, err)
	require.NotNil(t, state.operationTurn.blocked)
	assert.Nil(t, state.operationTurn.next)
	assert.Equal(t, operationBlockedName, state.terminalTool)
	state = &graphExecutionState{operationTurn: &operationTurn{}}
	_, _, err = g.reportBlockedOperation(state, `{"type":"service_restart_trigger"}`, 1)
	require.Error(t, err)
	assert.Nil(t, state.operationTurn.blocked)
}
