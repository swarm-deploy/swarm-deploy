package assistant

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

type usageReportingToolExecutor interface {
	ExecuteWithUsage(ctx context.Context, req routing.Request) (string, conversation.TokenUsage, error)
}

func (g *graph) executeToolCall(
	ctx context.Context,
	toolCall llm.ToolCall,
	effectiveToolSet map[string]struct{},
	execution routing.ExecutionContext,
) (string, conversation.TokenUsage, bool, error) {
	definition, declared := g.toolDefinition(toolCall.Name)
	if !declared {
		return "", conversation.TokenUsage{}, false, errors.New("tool is not available to the assistant")
	}
	if definition.Writable {
		return "", conversation.TokenUsage{}, false, errors.New("mutating tools require deterministic confirmation")
	}
	if _, ok := effectiveToolSet[toolCall.Name]; !ok {
		return "", conversation.TokenUsage{}, false, fmt.Errorf("%w: %q; call tool_load with this exact name first",
			errToolSchemaNotLoaded, toolCall.Name)
	}

	ctx = routing.WithExecutionContext(ctx, execution)
	req := routing.Request{
		ToolName:   toolCall.Name,
		ToolCallID: toolCall.ID,
		Payload:    toolCall.Arguments,
	}
	var (
		result string
		usage  conversation.TokenUsage
		runErr error
	)
	if executor, ok := g.tools.(usageReportingToolExecutor); ok {
		result, usage, runErr = executor.ExecuteWithUsage(ctx, req)
	} else {
		result, runErr = g.tools.Execute(ctx, req)
	}
	if runErr != nil {
		return "", usage, definition.IncidentInvestigation, runErr
	}

	return result, usage, definition.IncidentInvestigation, nil
}

func (g *graph) effectiveToolDefinitions(effectiveToolSet map[string]struct{}) []routing.ToolDefinition {
	const extraMetaToolCapacity = 2
	definitions := g.tools.Definitions()
	filtered := make([]routing.ToolDefinition, 0, len(definitions)+extraMetaToolCapacity)
	for _, definition := range definitions {
		if definition.Writable {
			continue
		}
		if _, ok := effectiveToolSet[string(definition.Name)]; ok {
			filtered = append(filtered, definition)
		}
	}
	if _, ok := effectiveToolSet[toolLoadName]; ok {
		filtered = append(filtered, toolLoadDefinition())
	}
	if _, ok := effectiveToolSet[operationPrepareName]; ok {
		filtered = append(filtered, g.operationPrepareDefinition())
	}
	if _, ok := effectiveToolSet[operationBlockedName]; ok {
		filtered = append(filtered, operationBlockedDefinition())
	}
	return filtered
}

func modelTools(definitions []routing.ToolDefinition) []llm.Tool {
	modelToolList := make([]llm.Tool, 0, len(definitions))
	for _, definition := range definitions {
		modelToolList = append(modelToolList, llm.Tool{
			Name:                 string(definition.Name),
			Description:          definition.Description,
			ParametersJSONSchema: definition.ParametersJSONSchema,
		})
	}
	return modelToolList
}

// toolDefinition returns the executor-declared definition, including mutation and terminal behavior.
func (g *graph) toolDefinition(toolName string) (routing.ToolDefinition, bool) {
	for _, definition := range g.tools.Definitions() {
		if string(definition.Name) == toolName {
			return definition, true
		}
	}
	return routing.ToolDefinition{}, false
}

// isTerminalToolResultCandidate reports whether one terminal tool result can finish the request.
func (g *graph) isTerminalToolResultCandidate(results []toolExecutionResult) bool {
	if len(results) != 1 {
		return false
	}
	definition, ok := g.toolDefinition(results[0].toolName)
	return ok && definition.Terminal && !results[0].retryable && (results[0].success || definition.TerminalOnError)
}

func toolCallFailure(ctx context.Context, toolName string, runErr error) string {
	if !isConfigurationTool(toolName) {
		slog.ErrorContext(ctx, "[graph] failed to run mcp tool",
			slog.String("tool.name", toolName),
			slog.Any("err", runErr),
		)
	}
	return formatToolCallError(toolName, runErr)
}

func formatToolCallError(toolName string, runErr error) string {
	return fmt.Sprintf(
		"tool call failed: tool %q could not be executed. Error: %s",
		strings.TrimSpace(toolName),
		strings.TrimSpace(runErr.Error()),
	)
}

// Preserve the call ID needed to send an error result, without echoing invalid arguments.
func toolCallsForModelHistory(calls []llm.ToolCall) []llm.ToolCall {
	history := slices.Clone(calls)
	for i, call := range history {
		if !jsontext.Value(call.Arguments).IsValid() {
			history[i].Arguments = "{}"
			continue
		}
		if isConfigurationTool(call.Name) {
			if _, err := tools.ParseConfigGetSection(call.Arguments); err != nil {
				history[i].Arguments = "{}"
			}
		}
	}
	return history
}

const configurationToolName = string(config.AssistantToolNameSwarmDeployConfigGet)

func isConfigurationTool(name string) bool {
	return strings.TrimSpace(name) == configurationToolName
}
