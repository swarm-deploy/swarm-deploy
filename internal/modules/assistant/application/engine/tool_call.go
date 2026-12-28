package engine

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

type usageReportingToolExecutor interface {
	ExecuteWithUsage(ctx context.Context, req routing.Request) (string, domain.TokenUsage, error)
}

func (e *Engine) executeToolCall(
	ctx context.Context,
	toolCall domain.ModelToolCall,
	effectiveToolSet map[string]struct{},
	execution routing.ExecutionContext,
) (string, domain.TokenUsage, bool, error) {
	definition, declared := e.toolDefinition(toolCall.Name)
	if !declared {
		return "", domain.TokenUsage{}, false, errors.New("tool is not available to the assistant")
	}
	if definition.Writable {
		return "", domain.TokenUsage{}, false, errors.New("mutating tools require deterministic confirmation")
	}
	if _, ok := effectiveToolSet[toolCall.Name]; !ok {
		return "", domain.TokenUsage{}, false, fmt.Errorf("%w: %q; call tool_load with this exact name first",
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
		usage  domain.TokenUsage
		runErr error
	)
	if executor, ok := e.tools.(usageReportingToolExecutor); ok {
		result, usage, runErr = executor.ExecuteWithUsage(ctx, req)
	} else {
		result, runErr = e.tools.Execute(ctx, req)
	}
	if runErr != nil {
		return "", usage, definition.IncidentInvestigation, runErr
	}

	return result, usage, definition.IncidentInvestigation, nil
}

func isLogTool(name string) bool {
	return name == string(config.AssistantToolNameServiceLogsGet) ||
		name == string(config.AssistantToolNameServiceTaskLogsGet)
}

// The just-completed model request saw the full batch. Shorten only its log
// messages for future requests. Keep the original calls for postmortems.
func (s *executionState) compactReviewedLogs() {
	start := len(s.modelMessages) - len(s.lastToolResults)
	cloned := false
	for i, result := range s.lastToolResults {
		if !result.success || !isLogTool(result.toolName) {
			continue
		}
		content := tools.LogResultForHistory(result.content)
		if content == result.content {
			continue
		}
		if !cloned {
			// A provider may still hold the previous request's message slice.
			s.modelMessages = slices.Clone(s.modelMessages)
			cloned = true
		}
		s.modelMessages[start+i].Content = content
	}
}

func (e *Engine) effectiveToolDefinitions(effectiveToolSet map[string]struct{}) []routing.ToolDefinition {
	const extraMetaToolCapacity = 2
	definitions := e.tools.Definitions()
	filtered := make([]routing.ToolDefinition, 0, len(definitions)+extraMetaToolCapacity)
	for _, definition := range definitions {
		if definition.Writable {
			continue
		}
		if _, ok := effectiveToolSet[string(definition.Name)]; ok {
			filtered = append(filtered, definition)
		}
	}
	if _, ok := effectiveToolSet[ToolLoadToolName]; ok {
		filtered = append(filtered, toolLoadDefinition())
	}
	if _, ok := effectiveToolSet[OperationPrepareToolName]; ok {
		filtered = append(filtered, e.operationPrepareDefinition())
	}
	if _, ok := effectiveToolSet[OperationBlockedToolName]; ok {
		filtered = append(filtered, operationBlockedDefinition())
	}
	return filtered
}

func modelTools(definitions []routing.ToolDefinition) []domain.ModelTool {
	modelToolList := make([]domain.ModelTool, 0, len(definitions))
	for _, definition := range definitions {
		modelToolList = append(modelToolList, domain.ModelTool{
			Name:                 string(definition.Name),
			Description:          definition.Description,
			ParametersJSONSchema: definition.ParametersJSONSchema,
		})
	}
	return modelToolList
}

// toolDefinition returns the executor-declared definition, including mutation and terminal behavior.
func (e *Engine) toolDefinition(toolName string) (routing.ToolDefinition, bool) {
	for _, definition := range e.tools.Definitions() {
		if string(definition.Name) == toolName {
			return definition, true
		}
	}
	return routing.ToolDefinition{}, false
}

// isTerminalToolResultCandidate reports whether one terminal tool result can finish the request.
func (e *Engine) isTerminalToolResultCandidate(results []toolExecutionResult) bool {
	if len(results) != 1 {
		return false
	}
	definition, ok := e.toolDefinition(results[0].toolName)
	return ok && definition.Terminal && !results[0].retryable && (results[0].success || definition.TerminalOnError)
}

func toolCallFailure(ctx context.Context, toolName string, runErr error) string {
	if !isConfigurationTool(toolName) {
		slog.ErrorContext(ctx, "[engine] failed to run mcp tool",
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

// Preserve the call ID without replaying invalid arguments. Trace results carry
// the selected IDs or applied filters, so raw model arguments are unnecessary.
func toolCallsForModelHistory(calls []domain.ModelToolCall) []domain.ModelToolCall {
	history := slices.Clone(calls)
	for i, call := range history {
		if config.IsTraceTool(call.Name) || !jsontext.Value(call.Arguments).IsValid() {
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
