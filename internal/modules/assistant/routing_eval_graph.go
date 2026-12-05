package assistant

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem"
)

var (
	errRoutingEvalSchemaNotLoaded = errors.New("tool schema is not loaded; call tools_load with the exact name first")
	errPostmortemMixedBatch       = errors.New(
		"postmortem_generate must be the only call, after the evidence tools have completed",
	)
)

func (g *graph) retryableToolError(err error) bool {
	return errors.Is(err, errPostmortemMixedBatch) || (g.config.RoutingEvalSingleLoop &&
		(errors.Is(err, errRoutingEvalSchemaNotLoaded) || errors.Is(err, postmortem.ErrIncidentInvestigationRequired)))
}

// prepareRoutingEvalToolBatch enforces loop progress and hands mutations to the existing confirmation flow.
func (g *graph) prepareRoutingEvalToolBatch(
	ctx context.Context, state *graphExecutionState, calls []llm.ToolCall,
) bool {
	signature := routingEvalToolBatchSignature(calls)
	if signature != "" && signature == state.lastToolBatchSignature {
		for _, call := range calls {
			result := "tool call stopped: identical tool-call batch repeated without progress"
			state.recordToolCall(call, result, errors.New(result))
			state.modelMessages = append(state.modelMessages, llm.Message{
				Role: "tool", Name: call.Name, ToolCallID: call.ID, Content: result,
			})
			state.lastToolResults = append(state.lastToolResults, toolExecutionResult{
				toolName: call.Name, content: result, success: false,
			})
		}
		state.pendingToolCalls = nil
		state.toolIterations = g.toolIterationLimit()
		return true
	}
	state.lastToolBatchSignature = signature
	return g.startRoutingEvalOperation(ctx, state, calls)
}

func (g *graph) startRoutingEvalOperation(
	ctx context.Context, state *graphExecutionState, calls []llm.ToolCall,
) bool {
	if len(calls) != 1 {
		return false
	}
	definition, declared := g.toolDefinition(calls[0].Name)
	_, loaded := state.effectiveToolSet[calls[0].Name]
	if !declared || !loaded || !definition.Writable || g.routingEvalUnavailable(state, definition) {
		return false
	}
	intent, err := routingEvalOperationIntent(calls[0])
	if err != nil {
		return false
	}
	// A model-suggested count absent from the user's text is missing input, not a user decision.
	// The existing numeric clarification flow collects it without another model call.
	if intent.Replicas != nil && !routingEvalReplicaCountInMessage(state.userMessage, *intent.Replicas) {
		intent.Replicas = nil
	}
	answer, usage := state.operationTurn.startPendingOperation(ctx, intent)
	state.usage.Add(usage)
	state.answer = answer
	state.operationStarted = true
	state.recordToolCall(calls[0], routingEvalPendingOperationResult, nil)
	state.pendingToolCalls = nil
	return true
}

func routingEvalReplicaCountInMessage(message string, count uint64) bool {
	words := strings.FieldsFunc(message, func(ch rune) bool {
		return unicode.IsSpace(ch) || strings.ContainsRune(",;:!?()[]{}\"`", ch)
	})
	for _, word := range words {
		if parsed, ok := parseReplicas(strings.TrimSuffix(word, ".")); ok && parsed == count {
			return true
		}
	}
	return false
}

func (g *graph) executeGraphToolCall(
	ctx context.Context, state *graphExecutionState, call llm.ToolCall, batchSize int,
) (string, bool, error) {
	if call.Name == "postmortem_generate" && batchSize != 1 {
		return "", false, errPostmortemMixedBatch
	}
	if !g.config.RoutingEvalSingleLoop {
		return g.executeToolCall(ctx, call, state.effectiveToolSet, state.toolExecutionContext())
	}
	if call.Name == routingEvalToolsLoadName {
		result, err := g.executeRoutingEvalToolsLoad(state, call)
		return result, false, err
	}
	if _, loaded := state.effectiveToolSet[call.Name]; !loaded {
		return "", false, errRoutingEvalSchemaNotLoaded
	}
	if definition, declared := g.toolDefinition(call.Name); declared && definition.Writable {
		if batchSize != 1 {
			return "", false, errors.New("request a writable operation as the only call in the response")
		}
		if _, err := routingEvalOperationIntent(call); err != nil {
			return "", false, err
		}
		return "", false, errors.New("operation is unavailable in this chat")
	}
	return g.executeToolCall(ctx, call, state.effectiveToolSet, state.toolExecutionContext())
}
