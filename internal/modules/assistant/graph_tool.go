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
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/router"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

func (g *graph) executeToolCall(
	ctx context.Context,
	toolCall llm.ToolCall,
	effectiveToolSet map[string]struct{},
	execution routing.ExecutionContext,
) (string, bool, error) {
	definition, declared := g.toolDefinition(toolCall.Name)
	if !declared {
		return "", false, errors.New("tool is not available to the assistant")
	}
	if definition.Writable {
		return "", false, errors.New("mutating tools require deterministic confirmation")
	}
	if _, ok := effectiveToolSet[toolCall.Name]; !ok {
		if experimentToolLoading && experimentLoadingRecovery {
			return "", false, fmt.Errorf("%w: %q; call tool_load with this exact name first; "+
				"only catalog tools permitted by the global allowlist can be loaded", errToolSchemaNotLoaded, toolCall.Name)
		}
		if experimentToolLoading && experimentOptimizedLoading {
			return "", false, fmt.Errorf("schema for %q is not loaded; call tool_load with this exact name first; "+
				"only catalog tools permitted by the global allowlist can be loaded", toolCall.Name)
		}
		return "", false, errors.New("tool is not allowed by the selected assistant capabilities")
	}

	ctx = routing.WithExecutionContext(ctx, execution)
	result, runErr := g.tools.Execute(ctx, routing.Request{
		ToolName:   toolCall.Name,
		ToolCallID: toolCall.ID,
		Payload:    toolCall.Arguments,
	})
	if runErr != nil {
		return "", definition.IncidentInvestigation, runErr
	}

	return result, definition.IncidentInvestigation, nil
}

func (g *graph) effectiveToolDefinitions(effectiveToolSet map[string]struct{}) []routing.ToolDefinition {
	definitions := g.tools.Definitions()
	filtered := make([]routing.ToolDefinition, 0, len(definitions)+1)
	for _, definition := range definitions {
		if definition.Writable {
			continue
		}
		if _, ok := effectiveToolSet[string(definition.Name)]; ok {
			filtered = append(filtered, definition)
		}
	}
	if _, ok := effectiveToolSet[assistantCapabilityRequestTool]; ok {
		filtered = append(filtered, capabilityRequestDefinition())
	}
	if _, ok := effectiveToolSet[toolLoadName]; ok {
		filtered = append(filtered, toolLoadDefinition())
	}
	if _, ok := effectiveToolSet[operationPrepareName]; ok {
		filtered = append(filtered, g.operationPrepareDefinition())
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

// Guidance without live evidence only needs the built-in security report and read-only capability expansion.
func (g *graph) responseToolSet(route router.Route, capabilities []router.Capability) map[string]struct{} {
	if route == router.RouteGeneral {
		return map[string]struct{}{assistantPromptInjectionReportTool: {}}
	}
	var toolSet map[string]struct{}
	if route == router.RoutePlatform && len(capabilities) == 0 {
		toolSet = map[string]struct{}{assistantPromptInjectionReportTool: {}}
	} else {
		toolSet = g.effectiveToolSet(capabilities)
	}
	if g.hasExpandableReadOnlyCapabilities(capabilities) {
		toolSet[assistantCapabilityRequestTool] = struct{}{}
	}
	return toolSet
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

func (g *graph) effectiveToolSet(capabilities []router.Capability) map[string]struct{} {
	return capabilityToolSet(g.allowedToolSet, capabilities)
}

// capabilityToolSet returns capability tools permitted by assistant.tools plus always-available built-ins.
func capabilityToolSet(allowedToolSet map[string]struct{}, capabilities []router.Capability) map[string]struct{} {
	toolSet := make(map[string]struct{})
	for _, capability := range capabilities {
		profile, ok := router.Profile(capability)
		if !ok {
			continue
		}
		for _, toolName := range profile.Tools {
			if len(allowedToolSet) > 0 {
				if _, allowed := allowedToolSet[toolName]; !allowed {
					continue
				}
			}
			toolSet[toolName] = struct{}{}
		}
	}
	for _, toolName := range assistantUtilityTools {
		if len(allowedToolSet) > 0 {
			if _, ok := allowedToolSet[toolName]; !ok {
				continue
			}
		}
		toolSet[toolName] = struct{}{}
	}
	for _, toolName := range assistantSecurityTools {
		toolSet[toolName] = struct{}{}
	}
	return toolSet
}

func capabilitiesNeedServiceContext(capabilities []router.Capability) bool {
	for _, capability := range capabilities {
		profile, ok := router.Profile(capability)
		if ok && profile.ServiceContext {
			return true
		}
	}
	return false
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
