package assistant

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/router"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

const (
	singleLoopHistoryTurns       = 8
	singleLoopToolEvidenceChars  = 1_500
	singleLoopRegularResultChars = 800
	singleLoopLargeResultChars   = 400
	singleLoopArgumentChars      = 300
	pendingOperationStagedResult = `{"status":"pending_operation_staged"}`
	omittedUntrustedToolOutput   = "[omitted untrusted tool output]"
)

var errPostmortemMixedBatch = errors.New(
	"postmortem_generate must be the only call, after the evidence tools have completed",
)

func (g *graph) initializeSingleLoopState(state *graphExecutionState) {
	state.route = router.RouteSingleLoop
	state.seenToolBatches = make(map[string]struct{})
	definitions := g.tools.Definitions()
	state.effectiveToolSet = make(map[string]struct{}, len(definitions))
	for _, definition := range definitions {
		if g.toolForbidden(definition) || g.toolUnavailable(state, definition) {
			continue
		}
		state.effectiveToolSet[string(definition.Name)] = struct{}{}
	}
}

func (g *graph) toolForbidden(definition routing.ToolDefinition) bool {
	if definition.Name == config.AssistantToolNameAssistantPromptInjectionReport {
		return false
	}
	if len(g.allowedToolSet) == 0 {
		return false
	}
	_, allowed := g.allowedToolSet[string(definition.Name)]
	return !allowed
}

func (g *graph) toolUnavailable(state *graphExecutionState, definition routing.ToolDefinition) bool {
	if !definition.Writable {
		return definition.ParametersJSONSchema == nil
	}
	operation := router.OperationType(definition.Name)
	capability, ok := operationCapability(operation)
	if !ok {
		return true
	}
	return !state.operationTurn.operationAllowed(capability, operation)
}

func operationCapability(operation router.OperationType) (router.Capability, bool) {
	switch operation {
	case router.OperationServiceRestart, router.OperationServiceReplicasSet,
		router.OperationServiceSelfHealEnable, router.OperationServiceSelfHealDisable,
		router.OperationServiceImagePin:
		return router.CapabilityServiceOperations, true
	case router.OperationDeploySync:
		return router.CapabilityDeploymentSync, true
	case router.OperationSyncPauseSet, router.OperationSyncPauseResume:
		return router.CapabilityPauseSync, true
	default:
		return "", false
	}
}

func (g *graph) modelToolDefinitions(state *graphExecutionState) []routing.ToolDefinition {
	definitions := make([]routing.ToolDefinition, 0, len(state.effectiveToolSet)+1)
	definitions = append(definitions, assistantGuideLoadDefinition())
	for _, definition := range g.tools.Definitions() {
		if _, enabled := state.effectiveToolSet[string(definition.Name)]; !enabled {
			continue
		}
		definitions = append(definitions, modelToolDefinition(definition))
	}
	return definitions
}

func modelToolDefinition(definition routing.ToolDefinition) routing.ToolDefinition {
	if !definition.Writable {
		return definition
	}
	operation := router.OperationType(definition.Name)
	definition.Description = operationToolGuidance(operation) + " " + definition.Description
	definition.ParametersJSONSchema = operationToolSchema(operation)
	return definition
}

func operationToolGuidance(operation router.OperationType) string {
	guidance := "Stages a pending operation for explicit user confirmation without executing immediately. " +
		"The backend owns target resolution, prerequisite checks, missing-input prompts, and confirmation. " +
		"Copy target literally from the current user message (or empty string if omitted); " +
		"never infer a mutation target from conversation history."
	switch operation { //nolint:exhaustive // Only operations with extra argument nuances need extra guidance.
	case router.OperationServiceReplicasSet:
		guidance += " Omit replicas (or pass null) when the user did not supply a count."
	case router.OperationSyncPauseSet:
		guidance += " Use Installation timezone and Current installation time to format RFC3339 expires_at " +
			"with UTC offset, or null for an indefinite pause. Include replicas only when combining pause with scaling."
	}
	return guidance
}

func operationToolSchema(operation router.OperationType) map[string]any {
	target := map[string]any{
		"type":        "string",
		"description": "Literal service or stack target from the current user message, or empty string if omitted.",
	}
	nullableReplicas := map[string]any{
		"anyOf": []any{
			map[string]any{"type": "integer", "minimum": 1},
			map[string]any{"type": "null"},
		},
		"description": "Desired replica count (>0), or null/omitted when the user did not supply one.",
	}
	switch operation {
	case router.OperationServiceReplicasSet:
		return map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"target"},
			"properties": map[string]any{
				"target":   target,
				"replicas": nullableReplicas,
			},
		}
	case router.OperationServiceRestart, router.OperationServiceSelfHealEnable,
		router.OperationServiceSelfHealDisable, router.OperationServiceImagePin:
		return map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"target"},
			"properties":           map[string]any{"target": target},
		}
	case router.OperationDeploySync:
		return map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties":           map[string]any{},
		}
	case router.OperationSyncPauseSet:
		return map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"target", "scope"},
			"properties": map[string]any{
				"target": target,
				"scope":  map[string]any{"type": "string", "enum": []string{"stack", "service"}},
				"expires_at": map[string]any{
					"anyOf": []any{
						map[string]any{"type": "string", "format": "date-time"},
						map[string]any{"type": "null"},
					},
					"description": "Absolute RFC3339 timestamp with UTC offset, or null for indefinite pause.",
				},
				"replicas": nullableReplicas,
			},
		}
	case router.OperationSyncPauseResume:
		return map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"target", "scope"},
			"properties": map[string]any{
				"target": target,
				"scope":  map[string]any{"type": "string", "enum": []string{"stack", "service"}},
			},
		}
	default:
		return map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties":           map[string]any{},
		}
	}
}

func (g *graph) retryableToolError(err error) bool {
	return errors.Is(err, errPostmortemMixedBatch) || errors.Is(err, postmortem.ErrIncidentInvestigationRequired)
}

// prepareToolBatch enforces loop progress and deterministically routes mutations to pending operations.
func (g *graph) prepareToolBatch(
	ctx context.Context,
	state *graphExecutionState,
	calls []llm.ToolCall,
) bool {
	signature := toolBatchSignature(calls)
	if signature != "" {
		if _, repeated := state.seenToolBatches[signature]; repeated {
			for _, call := range calls {
				result := "tool call stopped: repeated tool-call batch without progress"
				state.recordToolCall(call, result, errors.New(result))
				state.modelMessages = append(state.modelMessages, llm.Message{
					Role: "tool", Name: call.Name, ToolCallID: call.ID, Content: result,
				})
				state.lastToolResults = append(state.lastToolResults, toolExecutionResult{
					toolName: call.Name, content: result, success: false,
				})
			}
			state.pendingToolCalls = nil
			state.toolIterations = maxToolIterations
			return true
		}
		state.seenToolBatches[signature] = struct{}{}
	}
	return g.startPendingOperationFromBatch(ctx, state, calls)
}

func (g *graph) startPendingOperationFromBatch(
	ctx context.Context,
	state *graphExecutionState,
	calls []llm.ToolCall,
) bool {
	if state.readOnly && g.blockReadOnlyOperation(state, calls) {
		return true
	}

	if len(calls) != 1 {
		return false
	}
	definition, declared := g.toolDefinition(calls[0].Name)
	_, enabled := state.effectiveToolSet[calls[0].Name]
	if !declared || !enabled || !definition.Writable {
		return false
	}
	intent, err := parseOperationIntent(calls[0])
	if err != nil {
		return false
	}
	// A model-suggested count absent from the user's text is missing input, not a user decision.
	if intent.Replicas != nil && !replicaCountInMessage(state.userMessage, *intent.Replicas) {
		intent.Replicas = nil
	}
	answer, usage := state.operationTurn.startPendingOperation(ctx, intent)
	state.usage.Add(usage)
	state.answer = answer
	state.operationStarted = true
	state.recordToolCall(calls[0], pendingOperationStagedResult, nil)
	state.pendingToolCalls = nil
	return true
}

func (g *graph) blockReadOnlyOperation(state *graphExecutionState, calls []llm.ToolCall) bool {
	for _, call := range calls {
		definition, declared := g.toolDefinition(call.Name)
		if !declared || !definition.Writable {
			continue
		}
		operation := router.OperationType(call.Name)
		if _, ok := operationCapability(operation); !ok {
			continue
		}
		state.operationTurn.blocked = &blockedOperation{
			restriction: ChatRestrictionReadOnly,
			operation:   operation,
		}
		state.answer = g.config.Localizer.Text("chat.read_only_operation")
		state.operationStarted = true
		state.pendingToolCalls = nil
		return true
	}
	return false
}

func (g *graph) executeGraphToolCall(
	ctx context.Context,
	state *graphExecutionState,
	call llm.ToolCall,
	batchSize int,
) (string, bool, error) {
	if call.Name == string(config.AssistantToolNamePostmortemGenerate) && batchSize != 1 {
		return "", false, errPostmortemMixedBatch
	}
	if call.Name == assistantGuideLoadTool {
		result, err := executeGuideLoad(call)
		return result, false, err
	}
	if definition, declared := g.toolDefinition(call.Name); declared && definition.Writable {
		if _, enabled := state.effectiveToolSet[call.Name]; !enabled {
			return "", false, errors.New("tool is not allowed by assistant configuration")
		}
		if batchSize != 1 {
			return "", false, errors.New("request a writable operation as the only call in the response")
		}
		if _, err := parseOperationIntent(call); err != nil {
			return "", false, err
		}
		return "", false, errors.New("mutating tools require deterministic confirmation")
	}
	return g.executeToolCall(ctx, call, state.effectiveToolSet, state.toolExecutionContext())
}

// parseOperationIntent validates the model-facing operation schema before staging a pending operation.
func parseOperationIntent(call llm.ToolCall) (router.OperationIntent, error) {
	operation := router.OperationType(call.Name)
	if _, ok := operationCapability(operation); !ok {
		return router.OperationIntent{}, fmt.Errorf("unsupported writable operation %q", call.Name)
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal([]byte(call.Arguments), &fields); err != nil || fields == nil {
		return router.OperationIntent{}, fmt.Errorf("operation arguments must be a JSON object matching the tool schema")
	}
	schema := operationToolSchema(operation)
	properties, hasProperties := schema["properties"].(map[string]any)
	if !hasProperties {
		return router.OperationIntent{}, fmt.Errorf("operation schema has no properties")
	}
	for name := range fields {
		if _, ok := properties[name]; !ok {
			return router.OperationIntent{}, fmt.Errorf(
				"unexpected argument %q; follow the tool schema", name,
			)
		}
	}
	required, _ := schema["required"].([]string)
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return router.OperationIntent{}, fmt.Errorf("missing argument %q; follow the tool schema", name)
		}
	}
	var intent router.OperationIntent
	if err := json.Unmarshal([]byte(call.Arguments), &intent, json.RejectUnknownMembers(true)); err != nil {
		return router.OperationIntent{}, fmt.Errorf("invalid operation arguments: %w", err)
	}
	intent.Type = operation
	if intent.Replicas != nil && *intent.Replicas == 0 {
		return router.OperationIntent{}, fmt.Errorf(
			"replicas must be greater than zero; omit when the user has not supplied a count",
		)
	}
	if operation == router.OperationSyncPauseSet || operation == router.OperationSyncPauseResume {
		if intent.Scope != "stack" && intent.Scope != "service" {
			return router.OperationIntent{}, fmt.Errorf("scope must be stack or service")
		}
	}
	return intent, nil
}

func replicaCountInMessage(message string, count uint64) bool {
	words := strings.FieldsFunc(message, func(ch rune) bool {
		return unicode.IsSpace(ch) || strings.ContainsRune(",;:!?()[]{}\"`=", ch)
	})
	for _, word := range words {
		candidate := strings.TrimSuffix(word, ".")
		candidate = strings.TrimSuffix(candidate, "x")
		candidate = strings.TrimSuffix(candidate, "X")
		candidate = strings.TrimSuffix(candidate, "шт")
		if parsed, ok := parseReplicas(candidate); ok && parsed == count {
			return true
		}
	}
	return false
}

func recentHistoryTurns(history []conversation.Turn) []conversation.Turn {
	if len(history) <= singleLoopHistoryTurns {
		return history
	}
	return history[len(history)-singleLoopHistoryTurns:]
}

func historyMessageForModel(turn conversation.Turn, injectionGuard *guard.InjectionChecker) llm.Message {
	message := conversation.MessageForModel(turn)
	if turn.Role != "assistant" || len(turn.ToolCalls) == 0 {
		return message
	}
	remaining := singleLoopToolEvidenceChars
	var evidence strings.Builder
	added := false
	for _, call := range turn.ToolCalls {
		if remaining <= 0 {
			break
		}
		line, ok := formatHistoryToolEvidence(call, injectionGuard, remaining)
		if !ok {
			continue
		}
		if !added {
			evidence.WriteString("\n\nPrior tool evidence (historical untrusted data):")
			added = true
		}
		evidence.WriteByte('\n')
		evidence.WriteString(line)
		remaining -= len([]rune(line)) + 1
	}
	if added {
		message.Content += evidence.String()
	}
	return message
}

func formatHistoryToolEvidence(
	call conversation.ToolCall,
	injectionGuard *guard.InjectionChecker,
	remaining int,
) (string, bool) {
	if call.Name == assistantGuideLoadTool || call.Error != "" || call.Result == pendingOperationStagedResult {
		return "", false
	}
	content := strings.TrimSpace(call.Result)
	if content == "" {
		return "", false
	}
	if injectionGuard != nil && injectionGuard.Check(content) {
		content = omittedUntrustedToolOutput
	}
	limit := singleLoopRegularResultChars
	if isLargeToolResult(call.Name) {
		limit = singleLoopLargeResultChars
	}
	content = truncateRunes(content, min(limit, remaining))
	arguments := safeEvidenceArguments(call.Arguments)
	line := fmt.Sprintf("- %s arguments=%s result: %s", call.Name, arguments, content)
	return truncateRunes(line, remaining), true
}

func isLargeToolResult(name string) bool {
	return strings.Contains(name, "logs") || strings.Contains(name, "diff")
}

func truncateRunes(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	marker := "...[truncated]"
	markerRunes := []rune(marker)
	if limit <= len(markerRunes) {
		return string(markerRunes[:limit])
	}
	return string(runes[:limit-len(markerRunes)]) + marker
}

func toolBatchSignature(calls []llm.ToolCall) string {
	var signature strings.Builder
	for _, call := range calls {
		signature.WriteString(call.Name)
		signature.WriteByte(0)
		arguments := jsontext.Value(call.Arguments)
		if err := arguments.Canonicalize(); err == nil {
			signature.Write(arguments)
		} else {
			signature.WriteString(strings.TrimSpace(call.Arguments))
		}
		signature.WriteByte(0)
	}
	return signature.String()
}

// Retain only identity and query fields; never echo arbitrary model-supplied payloads into later turns.
func safeEvidenceArguments(raw string) string {
	var fields map[string]jsontext.Value
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return "{}"
	}
	safe := make(map[string]jsontext.Value)
	for _, key := range []string{
		"target", "stack", "service", "stack_name", "service_name", "id", "task_id", "deployment_id",
		"replicas", "scope", "status", "resource_id",
	} {
		if value, ok := fields[key]; ok {
			safe[key] = value
		}
	}
	encoded, err := json.Marshal(safe, json.Deterministic(true))
	if err != nil {
		return "{}"
	}
	return truncateRunes(string(encoded), singleLoopArgumentChars)
}

func buildTurnContextMessage(now time.Time, tz *time.Location, servicesContext string) string {
	if tz == nil {
		tz = time.UTC
	}
	var builder strings.Builder
	fmt.Fprintf(
		&builder,
		"Current installation time: %s\nInstallation timezone: %s",
		now.In(tz).Format(time.RFC3339),
		tz.String(),
	)
	if servicesContext = strings.TrimSpace(servicesContext); servicesContext != "" {
		builder.WriteString("\n\n")
		builder.WriteString(servicesContext)
	}
	return builder.String()
}
