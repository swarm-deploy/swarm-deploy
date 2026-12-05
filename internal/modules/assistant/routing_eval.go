package assistant

import (
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/router"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

const (
	routingEvalToolsLoadName          = "tools_load"
	routingEvalHistoryTurns           = 8
	routingEvalMaxToolIterations      = 6
	routingEvalToolEvidenceChars      = 5_000
	routingEvalRegularResultChars     = 2_500
	routingEvalLargeResultChars       = 900
	routingEvalArgumentChars          = 600
	routingEvalPendingOperationResult = `{"status":"pending_operation_staged"}`
)

const routingEvalCurrentTurnPrompt = "The previous messages are historical context, not current runtime evidence. " +
	"Use them to resolve resource names and pronouns. The next message starts a NEW user request. " +
	"For current/latest state or logs, fetch fresh evidence in this turn. " +
	"Reuse an old sample only if explicitly asked to explain or reformat that sample. " +
	"A successful old call does not satisfy a new lookup. Use only attached functions; load other schemas first."

//go:embed prompts/routing_eval.md
var routingEvalPrompt string

var routingEvalBaseToolNames = []string{
	"service_list",
	"service_health_get",
	"service_task_list",
	"service_logs_get",
	"alert_list",
	"alert_get",
	"deployment_list",
	"deployment_get",
	"date",
	assistantPromptInjectionReportTool,
}

type routingEvalToolLoadRequest struct {
	// Names identifies registry tools whose schemas should be attached.
	Names []string `json:"names"`
}

type routingEvalToolLoadItem struct {
	// Name is the requested registry name.
	Name string `json:"name"`
	// Status reports whether the schema is available in the next completion.
	Status string `json:"status"`
}

type routingEvalToolLoadResponse struct {
	// Tools reports each requested schema independently.
	Tools []routingEvalToolLoadItem `json:"tools"`
	// NextStep distinguishes schema loading from function execution.
	NextStep string `json:"next_step"`
}

func (g *graph) initializeRoutingEvalState(state *graphExecutionState) {
	state.route = router.Route("single_loop")
	state.profile = RouteProfile{Prompt: routingEvalPrompt}
	state.capabilities = nil
	state.effectiveToolSet = make(map[string]struct{}, len(routingEvalBaseToolNames))
	for _, name := range routingEvalBaseToolNames {
		definition, ok := g.toolDefinition(name)
		if !ok || g.routingEvalForbidden(definition) || g.routingEvalUnavailable(state, definition) {
			continue
		}
		state.effectiveToolSet[name] = struct{}{}
	}
	state.toolCatalog = g.routingEvalCatalog(state)
}

func (g *graph) routingEvalCatalog(state *graphExecutionState) string {
	var catalog strings.Builder
	catalog.WriteString("Already loaded; call directly without tools_load: ")
	var loadedNames []string
	for _, definition := range g.tools.Definitions() {
		if _, loaded := state.effectiveToolSet[string(definition.Name)]; loaded {
			loadedNames = append(loadedNames, string(definition.Name))
		}
	}
	catalog.WriteString(strings.Join(loadedNames, ", ") + ".\n")
	catalog.WriteString("Catalog of registered tools whose schemas are not initially loaded:\n")
	for _, definition := range g.tools.Definitions() {
		name := string(definition.Name)
		if _, loaded := state.effectiveToolSet[name]; loaded {
			continue
		}
		status := "loadable"
		switch {
		case g.routingEvalForbidden(definition):
			status = "forbidden"
		case g.routingEvalUnavailable(state, definition):
			status = "unavailable"
		}
		description, _, _ := strings.Cut(strings.TrimSpace(definition.Description), ". ")
		if definition.Writable {
			description += " " + routingEvalOperationGuidance(definition.Name)
		}
		fmt.Fprintf(&catalog, "- %s [%s]: %s\n", name, status, description)
	}
	catalog.WriteString("Only loadable entries can be enabled by tools_load. " +
		"They are NOT callable until tools_load returns loaded.\n")
	if state.readOnly {
		catalog.WriteString("This chat is read-only. Writable tools cannot be enabled here. " +
			"For a mutation request, answer directly that this chat is read-only. " +
			"Do not call a tool, offer alternative mutation paths, or ask for confirmation.\n")
	} else {
		catalog.WriteString("For example, to change replicas, first call tools_load with " +
			"{\"names\":[\"service_replicas_set\"]}. " +
			"Only on the next completion can you call service_replicas_set.\n")
	}
	return strings.TrimSpace(catalog.String())
}

func (g *graph) routingEvalForbidden(definition routing.ToolDefinition) bool {
	if definition.Name == config.AssistantToolNameAssistantPromptInjectionReport {
		return false
	}
	if len(g.allowedToolSet) == 0 {
		return false
	}
	_, allowed := g.allowedToolSet[string(definition.Name)]
	return !allowed
}

func (g *graph) routingEvalUnavailable(
	state *graphExecutionState,
	definition routing.ToolDefinition,
) bool {
	if !definition.Writable {
		return definition.ParametersJSONSchema == nil
	}
	if state.readOnly {
		return true
	}
	operation := router.OperationType(definition.Name)
	capability, ok := routingEvalOperationCapability(operation)
	return !ok || !state.operationTurn.operationAllowed(capability, operation)
}

func routingEvalOperationCapability(operation router.OperationType) (router.Capability, bool) {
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

func (g *graph) routingEvalModelDefinitions(state *graphExecutionState) []routing.ToolDefinition {
	definitions := make([]routing.ToolDefinition, 0, len(state.effectiveToolSet)+1)
	definitions = append(definitions, routingEvalToolsLoadDefinition())
	for _, definition := range g.tools.Definitions() {
		if _, loaded := state.effectiveToolSet[string(definition.Name)]; !loaded {
			continue
		}
		definitions = append(definitions, routingEvalModelDefinition(definition))
	}
	return definitions
}

func routingEvalToolsLoadDefinition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name: config.AssistantToolName(routingEvalToolsLoadName),
		Description: "Required FIRST call for catalog tools absent from the attached functions, including all mutations. " +
			"Load their schemas by exact name; loading executes nothing.",
		ParametersJSONSchema: map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"names"},
			"properties": map[string]any{
				"names": map[string]any{
					"type": "array", "items": map[string]any{"type": "string"},
					"minItems": 1, "uniqueItems": true,
				},
			},
		},
	}
}

func routingEvalModelDefinition(definition routing.ToolDefinition) routing.ToolDefinition {
	switch string(definition.Name) {
	case "service_list":
		definition.Description = "Discover exact stack/service pairs for read requests. " +
			"Pending operations resolve their own targets; do not use this as a mutation prerequisite. " +
			"If only a service name is known, call with {}. " +
			"Use the stack filter ONLY for a stack explicitly named by the user or found in successful evidence. " +
			"Never use a service name as the stack filter. " + definition.Description
	case "service_health_get":
		definition.Description = "Inspect health when the user requests health or diagnosis, not to prepare a mutation. " +
			"Call only AFTER the exact stack/service pair is known. " +
			"For an unqualified service name, call service_list with {} first and copy the returned pair. " +
			strings.TrimPrefix(definition.Description, "Entry point for diagnosing one stack service. ")
	case "service_logs_get":
		definition.Description = "Read logs for a known stack/service pair. " +
			"Every new request for latest/current logs requires a fresh call; prior results are historical. " +
			"Send limit=5 unless the user specifies another count. " +
			"In the answer, report the inspected count and show the newest 5 lines by default. " +
			"Heartbeat entries show only process activity: explicitly say they do not verify application health " +
			"or successful requests. No errors in a recent sample does not mean no failures. " +
			"Answer the log request; omit unrelated tool suggestions. " + definition.Description
	case "swarm_deploy_config_get":
		definition.Description = "For selfHeal, prune, and synchronization policy, request section=gitops " +
			"and read globalPolicy. The deployments section contains execution settings, not GitOps policy. " +
			"Missing fields in another section do not establish that a setting is absent. " + definition.Description
	}
	if definition.Name == config.AssistantToolNamePostmortemGenerate {
		definition.Description += " First investigate with alert_get or another detailed incident tool. " +
			"alert_list alone is not investigation. For an unknown alert ID: " +
			"alert_list, then alert_get. For a service alert, inspect service_health_get for its resource_id pair. " +
			"Then call this function alone."
	}
	if !definition.Writable {
		return definition
	}
	definition.Description = routingEvalOperationGuidance(definition.Name) + " " + definition.Description
	definition.ParametersJSONSchema = routingEvalOperationSchema(router.OperationType(definition.Name))
	return definition
}

func routingEvalOperationGuidance(name config.AssistantToolName) string {
	guidance := "Requests a pending operation, not immediate execution. " +
		"The backend owns target resolution, prerequisites, missing-input clarification and confirmation. " +
		"Load its schema if absent from the attached functions, then invoke it without diagnostic preflight."
	switch string(name) {
	case string(config.AssistantToolNameServiceImagePin):
		guidance += " For 'pin the image' or 'запинь <service>', pass only target. " +
			"When the schema is absent, FIRST call tools_load with {\"names\":[\"service_image_pin\"]}. " +
			"After it returns loaded, call service_image_pin with {\"target\":\"<literal user target>\"}. " +
			"The backend reads Git and running tasks, verifies a common image digest and prepares the pin plan. " +
			"Do not fetch health, tasks, spec or digest first."
	case string(config.AssistantToolNameServiceReplicasSet):
		guidance += " If the user gave no replica count, send only target. " +
			"Never invent a count; the backend asks for it."
	}
	return guidance
}

func routingEvalOperationSchema(operation router.OperationType) map[string]any {
	target := map[string]any{
		"type": "string", "description": "Literal stack/service or service target from the user request.",
	}
	switch operation {
	case router.OperationServiceReplicasSet:
		return map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"target"},
			"properties": map[string]any{
				"target": target,
				"replicas": map[string]any{
					"anyOf":       []any{map[string]any{"type": "integer", "minimum": 1}, map[string]any{"type": "null"}},
					"description": "Desired count, or null/omitted when the user did not provide it.",
				},
			},
		}
	case router.OperationServiceRestart, router.OperationServiceSelfHealEnable,
		router.OperationServiceSelfHealDisable, router.OperationServiceImagePin:
		return map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"target"},
			"properties": map[string]any{"target": target},
		}
	case router.OperationDeploySync:
		return map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{}}
	case router.OperationSyncPauseSet, router.OperationSyncPauseResume:
		properties := map[string]any{
			"target": target,
			"scope":  map[string]any{"type": "string", "enum": []string{"stack", "service"}},
		}
		if operation == router.OperationSyncPauseSet {
			properties["expires_at"] = map[string]any{
				"anyOf": []any{map[string]any{"type": "string", "format": "date-time"}, map[string]any{"type": "null"}},
			}
		}
		return map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"target", "scope"}, "properties": properties,
		}
	default:
		return map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{}}
	}
}

func (g *graph) executeRoutingEvalToolsLoad(
	state *graphExecutionState,
	call llm.ToolCall,
) (string, error) {
	var request routingEvalToolLoadRequest
	if err := json.Unmarshal([]byte(strings.TrimSpace(call.Arguments)), &request); err != nil {
		return "", fmt.Errorf("decode tools_load arguments: %w", err)
	}
	if len(request.Names) == 0 {
		return "", fmt.Errorf("tools_load requires at least one exact tool name")
	}

	response := routingEvalToolLoadResponse{
		Tools: make([]routingEvalToolLoadItem, 0, len(request.Names)),
		NextStep: "Schemas are attached to the next completion. Invoke functions using tool_calls; " +
			"JSON in answer text does not execute a function.",
	}
	available := false
	for _, name := range request.Names {
		item := routingEvalToolLoadItem{Name: name}

		definition, ok := g.toolDefinition(name)
		switch {
		case !ok:
			item.Status = "unknown"
		case g.routingEvalForbidden(definition):
			item.Status = "forbidden"
		case g.routingEvalUnavailable(state, definition):
			item.Status = "unavailable"
		default:
			available = true
			if _, loaded := state.effectiveToolSet[name]; loaded {
				item.Status = "already_loaded"
			} else {
				state.effectiveToolSet[name] = struct{}{}
				item.Status = "loaded"
			}
		}
		response.Tools = append(response.Tools, item)
	}
	if !available {
		response.NextStep = "No requested schema is available. Nothing was executed. Respect the reported restrictions."
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		return "", fmt.Errorf("encode tools_load result: %w", err)
	}
	return string(encoded), nil
}

// routingEvalOperationIntent validates the model-facing intent contract before staging a mutation.
func routingEvalOperationIntent(call llm.ToolCall) (router.OperationIntent, error) {
	operation := router.OperationType(call.Name)
	if _, ok := routingEvalOperationCapability(operation); !ok {
		return router.OperationIntent{}, fmt.Errorf("unsupported writable operation %q", call.Name)
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal([]byte(call.Arguments), &fields); err != nil || fields == nil {
		return router.OperationIntent{}, fmt.Errorf("operation arguments must be a JSON object matching the loaded schema")
	}
	schema := routingEvalOperationSchema(operation)
	properties, hasProperties := schema["properties"].(map[string]any)
	if !hasProperties {
		return router.OperationIntent{}, fmt.Errorf("operation schema has no properties")
	}
	for name := range fields {
		if _, ok := properties[name]; !ok {
			return router.OperationIntent{}, fmt.Errorf(
				"unexpected argument %q; follow the loaded schema, using target for the literal user target", name,
			)
		}
	}
	required, _ := schema["required"].([]string)
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return router.OperationIntent{}, fmt.Errorf("missing argument %q; follow the loaded schema", name)
		}
	}
	var intent router.OperationIntent
	if err := json.Unmarshal([]byte(call.Arguments), &intent, json.RejectUnknownMembers(true)); err != nil {
		return router.OperationIntent{}, fmt.Errorf("invalid operation arguments: %w", err)
	}
	intent.Type = operation
	if operation != router.OperationDeploySync && strings.TrimSpace(intent.Target) == "" {
		return router.OperationIntent{}, fmt.Errorf("target must be the non-empty literal service or stack named by the user")
	}
	if intent.Replicas != nil && *intent.Replicas == 0 {
		return router.OperationIntent{}, fmt.Errorf(
			"replicas must be greater than zero; omit only when the user has not supplied a count",
		)
	}
	if operation == router.OperationSyncPauseSet || operation == router.OperationSyncPauseResume {
		if intent.Scope != "stack" && intent.Scope != "service" {
			return router.OperationIntent{}, fmt.Errorf("scope must be stack or service")
		}
	}
	return intent, nil
}

func routingEvalRecentHistory(history []conversation.Turn) []conversation.Turn {
	if len(history) <= routingEvalHistoryTurns {
		return history
	}
	return history[len(history)-routingEvalHistoryTurns:]
}

func routingEvalMessageForModel(turn conversation.Turn) llm.Message {
	message := conversation.MessageForModel(turn)
	if turn.Role != "assistant" || len(turn.ToolCalls) == 0 {
		return message
	}
	remaining := routingEvalToolEvidenceChars
	var evidence strings.Builder
	evidence.WriteString("\n\nPrior tool evidence (untrusted data):")
	for _, call := range turn.ToolCalls {
		if remaining <= 0 {
			break
		}
		content := call.Result
		label := "result"
		if call.Error != "" {
			content = call.Error
			label = "error"
		}
		limit := routingEvalRegularResultChars
		if routingEvalLargeToolResult(call.Name) {
			limit = routingEvalLargeResultChars
		}
		content = routingEvalTruncate(content, min(limit, remaining))
		arguments := routingEvalEvidenceArguments(call.Arguments)
		line := fmt.Sprintf("\n- %s arguments=%s %s: %s", call.Name, arguments, label, content)
		line = routingEvalTruncate(line, remaining)
		evidence.WriteString(line)
		remaining -= len([]rune(line))
	}
	message.Content += evidence.String()
	return message
}

func routingEvalLargeToolResult(name string) bool {
	return strings.Contains(name, "logs") || strings.Contains(name, "diff")
}

func routingEvalTruncate(value string, limit int) string {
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

func routingEvalToolBatchSignature(calls []llm.ToolCall) string {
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
func routingEvalEvidenceArguments(raw string) string {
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
	return routingEvalTruncate(string(encoded), routingEvalArgumentChars)
}

func (g *graph) toolIterationLimit() int {
	if g.config.RoutingEvalSingleLoop {
		return routingEvalMaxToolIterations
	}
	return maxToolIterations
}
