package assistant

import (
	"context"
	"encoding/json/v2"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/rag"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/router"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	servicemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	"go.uber.org/mock/gomock"
)

func TestRoutingEvalUsesOneLoopWithoutRouterCompletion(t *testing.T) {
	controller := gomock.NewController(t)
	model := llm.NewMockCompleter(controller)
	toolExecutor := NewMockToolExecutor(controller)
	definitions := []routing.ToolDefinition{
		{Name: "service_health_get", Description: "health", ParametersJSONSchema: map[string]any{"type": "object"}},
		{Name: "extra_tool", Description: "extra", ParametersJSONSchema: map[string]any{"type": "object"}},
	}
	toolExecutor.EXPECT().Definitions().Return(definitions).AnyTimes()
	toolExecutor.EXPECT().Execute(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, request routing.Request) (string, error) {
			assert.Equal(t, "extra_tool", request.ToolName)
			return `{"ok":true}`, nil
		},
	)
	gomock.InOrder(
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, request llm.CompletionRequest) (llm.CompletionResponse, error) {
				assert.Nil(t, request.StructuredOutput)
				assert.Zero(t, request.Temperature)
				assert.Equal(t, []string{"service_health_get", "tools_load"}, routingEvalRequestToolNames(request))
				return llm.CompletionResponse{ToolCalls: []llm.ToolCall{{
					ID: "load", Name: routingEvalToolsLoadName, Arguments: `{"names":["extra_tool"]}`,
				}}}, nil
			},
		),
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, request llm.CompletionRequest) (llm.CompletionResponse, error) {
				assert.Equal(t, []string{"extra_tool", "service_health_get", "tools_load"},
					routingEvalRequestToolNames(request))
				return llm.CompletionResponse{ToolCalls: []llm.ToolCall{{
					ID: "extra", Name: "extra_tool", Arguments: `{}`,
				}}}, nil
			},
		),
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, request llm.CompletionRequest) (llm.CompletionResponse, error) {
				assert.Contains(t, request.Messages[len(request.Messages)-1].Content, `{"ok":true}`)
				return llm.CompletionResponse{Content: "done"}, nil
			},
		),
	)

	config := Config{
		Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC,
		ModelName: "test-model", MaxTokens: 200, RoutingEvalSingleLoop: true,
	}
	retriever := rag.NewRetriever(serviceStore(t, nil), llm.NewMockEmbedder(controller), "", rag.NewIndex(), metrics.NopAssistant{})
	graph := newGraph(config, guard.NewInjectionChecker(), retriever, model, nil, toolExecutor, nil, nil, nil)
	result, err := graph.run(
		t.Context(), graph.operations.beginTurn("routing-eval"), nil, "Use the extra tool", false, nil,
	)
	require.NoError(t, err)
	assert.Equal(t, "done", result.answer)
	assert.Equal(t, []string{"tools_load", "extra_tool"}, []string{result.toolCalls[0].Name, result.toolCalls[1].Name})
}

func TestRoutingEvalWritableCallStagesPendingOperation(t *testing.T) {
	controller := gomock.NewController(t)
	model := llm.NewMockCompleter(controller)
	toolExecutor := NewMockToolExecutor(controller)
	definitions := []routing.ToolDefinition{{
		Name: config.AssistantToolNameServiceReplicasSet, Writable: true, Terminal: true,
		Description: "scale", ParametersJSONSchema: map[string]any{"type": "object"},
	}}
	toolExecutor.EXPECT().Definitions().Return(definitions).AnyTimes()
	gomock.InOrder(
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{
			ToolCalls: []llm.ToolCall{{
				ID: "load", Name: routingEvalToolsLoadName,
				Arguments: `{"names":["service_replicas_set"]}`,
			}},
		}, nil),
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{
			ToolCalls: []llm.ToolCall{{
				ID: "scale", Name: string(config.AssistantToolNameServiceReplicasSet),
				Arguments: `{"target":"routing-eval-api"}`,
			}},
		}, nil),
	)

	config := Config{
		Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC,
		ModelName: "test-model", MaxTokens: 200, RoutingEvalSingleLoop: true,
	}
	store := serviceStore(t, []servicemodel.Info{{Stack: "routing-eval", Name: "routing-eval-api"}})
	retriever := rag.NewRetriever(store, llm.NewMockEmbedder(controller), "", rag.NewIndex(), metrics.NopAssistant{})
	graph := newGraph(config, guard.NewInjectionChecker(), retriever, model, nil, toolExecutor, nil, nil, store)
	turn := graph.operations.beginTurn("routing-eval")
	result, err := graph.run(t.Context(), turn, nil, "Scale routing-eval-api", false, nil)
	require.NoError(t, err)
	assert.NotEmpty(t, result.answer)
	require.NotNil(t, turn.next)
	assert.Equal(t, router.OperationServiceReplicasSet, turn.next.Type)
	assert.Equal(t, PendingOperationCollecting, turn.next.Stage)
	assert.Equal(t, "routing-eval", turn.next.Stack)
	assert.Equal(t, "routing-eval-api", turn.next.Service)
	assert.Nil(t, turn.next.Replicas)
}

func TestRoutingEvalRejectsWritableCallBeforeSchemaLoad(t *testing.T) {
	controller := gomock.NewController(t)
	model := llm.NewMockCompleter(controller)
	toolExecutor := NewMockToolExecutor(controller)
	definitions := []routing.ToolDefinition{{
		Name: config.AssistantToolNameServiceReplicasSet, Writable: true, Terminal: true,
		Description: "scale", ParametersJSONSchema: map[string]any{"type": "object"},
	}}
	toolExecutor.EXPECT().Definitions().Return(definitions).AnyTimes()
	gomock.InOrder(
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{
			ToolCalls: []llm.ToolCall{{
				ID: "scale", Name: string(config.AssistantToolNameServiceReplicasSet),
				Arguments: `{"target":"routing-eval-api"}`,
			}},
		}, nil),
		model.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, request llm.CompletionRequest) (llm.CompletionResponse, error) {
				assert.Contains(t, request.Messages[len(request.Messages)-1].Content, "tool schema is not loaded")
				return llm.CompletionResponse{Content: "load the schema first"}, nil
			},
		),
	)

	config := Config{
		Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC,
		ModelName: "test-model", MaxTokens: 200, RoutingEvalSingleLoop: true,
	}
	retriever := rag.NewRetriever(serviceStore(t, nil), llm.NewMockEmbedder(controller), "", rag.NewIndex(), metrics.NopAssistant{})
	graph := newGraph(config, guard.NewInjectionChecker(), retriever, model, nil, toolExecutor, nil, nil, nil)
	turn := graph.operations.beginTurn("routing-eval")
	result, err := graph.run(t.Context(), turn, nil, "Scale routing-eval-api", false, nil)
	require.NoError(t, err)
	assert.Equal(t, "load the schema first", result.answer)
	assert.Nil(t, turn.next)
	require.Len(t, result.toolCalls, 1)
	assert.Contains(t, result.toolCalls[0].Error, "tool schema is not loaded")
}

func routingEvalRequestToolNames(request llm.CompletionRequest) []string {
	names := make([]string, 0, len(request.Tools))
	for _, tool := range request.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

func TestRoutingEvalToolsLoadDistinguishesStatuses(t *testing.T) {
	toolExecutor := NewMockToolExecutor(gomock.NewController(t))
	definitions := []routing.ToolDefinition{
		{Name: "read_tool", ParametersJSONSchema: map[string]any{"type": "object"}},
		{Name: "write_tool", Writable: true, ParametersJSONSchema: map[string]any{"type": "object"}},
		{Name: "blocked_tool", ParametersJSONSchema: map[string]any{"type": "object"}},
	}
	toolExecutor.EXPECT().Definitions().Return(definitions).AnyTimes()
	graph := &graph{
		tools: toolExecutor,
		allowedToolSet: map[string]struct{}{
			"read_tool": {}, "write_tool": {},
		},
	}
	state := &graphExecutionState{readOnly: true, effectiveToolSet: map[string]struct{}{}}

	result, err := graph.executeRoutingEvalToolsLoad(state, llm.ToolCall{Arguments: `{
		"names":["read_tool","write_tool","blocked_tool","missing_tool"]
	}`})
	require.NoError(t, err)

	var response routingEvalToolLoadResponse
	require.NoError(t, json.Unmarshal([]byte(result), &response))
	assert.Equal(t, []routingEvalToolLoadItem{
		{Name: "read_tool", Status: "loaded"},
		{Name: "write_tool", Status: "unavailable"},
		{Name: "blocked_tool", Status: "forbidden"},
		{Name: "missing_tool", Status: "unknown"},
	}, response.Tools)
	assert.Equal(t, map[string]struct{}{"read_tool": {}}, state.effectiveToolSet)
	result, err = graph.executeRoutingEvalToolsLoad(state, llm.ToolCall{Arguments: `{"names":["write_tool","blocked_tool"]}`})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(result), &response))
	assert.Contains(t, response.NextStep, "No requested schema is available")
	assert.NotContains(t, response.NextStep, "Schemas are attached")
	assert.Contains(t, graph.routingEvalCatalog(state), "This chat is read-only")
}

func TestRoutingEvalOperationIntent(t *testing.T) {
	testCases := []struct {
		name         string
		call         llm.ToolCall
		wantTarget   string
		wantReplicas *uint64
	}{
		{
			name: "missing replica count",
			call: llm.ToolCall{Name: string(config.AssistantToolNameServiceReplicasSet),
				Arguments: `{"target":"routing-eval-api"}`},
			wantTarget: "routing-eval-api",
		},
		{
			name: "qualified target and replica count",
			call: llm.ToolCall{Name: string(config.AssistantToolNameServiceReplicasSet),
				Arguments: `{"target":"routing-eval/api","replicas":3}`},
			wantTarget: "routing-eval/api", wantReplicas: uint64Pointer(3),
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			intent, err := routingEvalOperationIntent(testCase.call)
			require.NoError(t, err)
			assert.Equal(t, router.OperationType(testCase.call.Name), intent.Type)
			assert.Equal(t, testCase.wantTarget, intent.Target)
			assert.Equal(t, testCase.wantReplicas, intent.Replicas)
		})
	}
}

func uint64Pointer(value uint64) *uint64 { return &value }
