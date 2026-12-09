package assistant

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

const catalogDescriptionLimit = 160

const toolLoadName = "tool_load"
const deploymentGetToolName = "deployment_get"
const deploymentListToolName = "deployment_list"
const alertListToolName = "alert_list"
const serviceListToolName = "service_list"
const dockerEventListToolName = "docker_event_list"
const deploymentTimelineToolName = "deploy_timeline_get"
const operationPrepareName = "operation_prepare"
const operationBlockedName = "operation_blocked"

var errToolSchemaNotLoaded = errors.New("tool schema is not loaded")

func unloadedToolBatchKey(state *graphExecutionState, calls []llm.ToolCall) string {
	unloaded := make([]string, 0, len(calls))
	for _, call := range calls {
		if _, ok := state.effectiveToolSet[call.Name]; !ok {
			unloaded = append(unloaded, call.Name)
		}
	}
	slices.Sort(unloaded)
	return strings.Join(unloaded, ",")
}

func toolLoadingGuidance(name string) string {
	switch name {
	case "tls_certificate_check":
		return "Distinguish TCP, handshake and certificate validation results. Report confirmed findings and missing checks."
	case "release_list":
		return "Resolve exact stack/service names from retrieved metadata or service_list before querying release history."
	case configurationToolName:
		return "Global application settings only. For a deployment UUID and its YAML, use " +
			"deployment_get with include_configuration=true. For a live service spec use service_spec_get. " +
			"The deployments section here is server execution policy, never a deployment snapshot."
	case serviceListToolName:
		return "This is the persisted catalog, not live Docker. A failed or interrupted deployment may not " +
			"appear here. Read all unfiltered pages to establish current runtime targets. " +
			"This catalog does not establish complete failed deployment history."
	case deploymentListToolName:
		return "For a short service name use service, omit stack unless the user specified one. " +
			"Discover failure/init history across stacks; service catalog misses unsuccessful deployments. " +
			"For diagnosis omit status unless the user requested a specific status: interrupted and " +
			"superseded attempts also matter. For current task/image failure use service_health_get."
	case deploymentTimelineToolName:
		return "Load together with deployment_list to resolve the ID. Already includes Docker events; " +
			"no separate docker_event_list is needed for this timeline. Report completeness."
	case deploymentGetToolName:
		return "Requires a deployment UUID, not stack/service. Find it with deployment_list first. " +
			"Contains saved init failure diagnostics and logs even after the temporary job is removed. " +
			"Do not query a missing live service for these retained logs."
	case alertListToolName:
		return "For a short service name and unknown stack search across stacks, never infer stack from RAG alone. " +
			"Load with deployment_get and follow deployment_id for the cause; " +
			"use alert_get when extra incident details are needed."
	case "postmortem_generate":
		return "Load with alert_list and deployment_get; investigate the cause first, then call this alone with {}."
	case "git_repository_diagnostics":
		return "Load with alert_get. If availability=false and alertId is present, read that alert for the cause " +
			"without asking permission for the read."
	case dockerEventListToolName:
		return "For a stack use stack_names; for stack/service use service_names. " +
			"Omit object_types unless the user specifically asks for one Docker object type: " +
			"service lifecycle events exclude container exits and starts. " +
			"Keep the default time window unless a different interval was requested. " +
			"One page cannot prove absence of errors or healthy operation."
	default:
		return ""
	}
}

// Loader state is request-scoped. Conversation evidence remains in the existing
// history; a later request must reload any schema it uses. Loading grants no rights.
func (g *graph) loadableDefinitions(readOnly bool) []routing.ToolDefinition {
	definitions := make([]routing.ToolDefinition, 0, len(g.tools.Definitions())+1)
	for _, definition := range g.tools.Definitions() {
		if definition.Writable {
			continue
		}
		name := string(definition.Name)
		if len(g.allowedToolSet) > 0 && name != assistantPromptInjectionReportTool {
			if _, ok := g.allowedToolSet[name]; !ok {
				continue
			}
		}
		definitions = append(definitions, definition)
	}
	if !readOnly {
		definitions = append(definitions, g.operationPrepareDefinition())
	}
	return definitions
}

func (g *graph) initializeToolLoading(state *graphExecutionState) {
	state.effectiveToolSet = map[string]struct{}{toolLoadName: {}, assistantPromptInjectionReportTool: {}}
	state.loadableToolSet = make(map[string]struct{})
	// Reuse the same lexical retriever; semantic retrieval remains governed by the
	// same configuration as the control. No model-based classification is added.
	var catalog strings.Builder
	catalog.WriteString("\nAvailable tools (name: purpose). " +
		"Call tool_load with exact names, multiple at once when useful. " +
		"Schemas are attached in tools on the next completion, not in the loader result. " +
		"Load before calling; repeated loading is harmless. Resolve unknown identities using service_list. ")
	if state.readOnly {
		state.effectiveToolSet[operationBlockedName] = struct{}{}
		catalog.WriteString("This chat permits read-only tools only. operation_prepare is unavailable. " +
			"For a supported mutation request call operation_blocked with its type; do not ask for a target or confirmation. ")
	} else {
		catalog.WriteString("For mutations load operation_prepare and pass the user's literal target and intention; " +
			"the backend collects missing details and asks for confirmation. Never execute a mutation directly. ")
	}
	catalog.WriteString("Use deploy_timeline_get for deployment chronology, deployment_list to find its ID. " +
		"Load tools yourself before telling the user to run commands.\n")
	for _, definition := range g.loadableDefinitions(state.readOnly) {
		state.loadableToolSet[string(definition.Name)] = struct{}{}
		description := []rune(strings.Join(strings.Fields(definition.Description), " "))
		if len(description) > catalogDescriptionLimit {
			description = description[:catalogDescriptionLimit]
		}
		fmt.Fprintf(&catalog, "%s: %s\n", definition.Name, string(description))
		if guidance := toolLoadingGuidance(string(definition.Name)); guidance != "" {
			fmt.Fprintf(&catalog, "  Workflow: %s\n", guidance)
		}
	}
	state.toolCatalog = catalog.String()
}

func toolLoadDefinition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name: toolLoadName,
		Description: "Load full schemas for named tools and their read-only prerequisites; " +
			"call with several names together. " +
			"Loading never executes tools or grants permissions.",
		ParametersJSONSchema: map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"names"},
			"properties": map[string]any{"names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
		},
	}
}

func (g *graph) operationPrepareDefinition() routing.ToolDefinition {
	operations := make([]string, 0)
	for _, definition := range g.tools.Definitions() {
		if !definition.Writable {
			continue
		}
		name := string(definition.Name)
		if len(g.allowedToolSet) > 0 {
			if _, ok := g.allowedToolSet[name]; !ok {
				continue
			}
		}
		operations = append(operations, name)
	}
	return routing.ToolDefinition{
		Name: operationPrepareName,
		Description: "Prepare a supported operation for deterministic clarification and explicit confirmation. " +
			"No mutation is executed. Preserve the literal user target, including short names. " +
			"Restart/self-heal/image-pin take only type and target. Replicas additionally takes replicas. " +
			"Never add scope to service operations. Correct invalid arguments and retry preparation. " +
			"Supported operations: " + strings.Join(operations, ", "),
		ParametersJSONSchema: map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"type", "target"},
			"properties": map[string]any{
				"type": map[string]any{"type": "string", "enum": operations},
				"target": map[string]any{"type": "string",
					"description": "Copy only the target text the user actually wrote. For 'restart api' use 'api', " +
						"never an expanded stack or Docker name. Empty only when no target was named."},
				"replicas": map[string]any{"type": "integer",
					"description": "For service_replicas_set or a service-scoped sync_pause_set."},
				"scope": map[string]any{"type": "string", "enum": []string{"stack", "service"},
					"description": "Only for sync_pause_set or sync_pause_resume. " +
						"Omit for restart, replicas and other service operations."},
				"expires_at": map[string]any{"type": "string", "format": "date-time", "description": "Only for sync_pause_set."},
			},
		},
	}
}

func (g *graph) executeToolLoad(state *graphExecutionState, arguments string) (string, error) {
	var request struct {
		Names []string `json:"names"`
	}
	if err := json.Unmarshal([]byte(arguments), &request, json.RejectUnknownMembers(true)); err != nil {
		return "", errors.New("tool_load expects names as an array of exact tool names")
	}
	if len(request.Names) == 0 || len(request.Names) > 12 {
		return "", errors.New("load between 1 and 12 tool names")
	}
	available := g.loadableDefinitions(state.readOnly)
	loaded := make([]string, 0, len(request.Names))
	for _, name := range request.Names {
		if !slices.ContainsFunc(available, func(d routing.ToolDefinition) bool { return string(d.Name) == name }) {
			return "", fmt.Errorf("tool %q is unavailable or disallowed", name)
		}
	}
	for _, name := range slices.Clone(request.Names) {
		for _, dependency := range toolLoadingDependencies(name) {
			if !slices.Contains(request.Names, dependency) &&
				slices.ContainsFunc(available, func(d routing.ToolDefinition) bool { return string(d.Name) == dependency }) {
				request.Names = append(request.Names, dependency)
			}
		}
	}
	for _, name := range request.Names {
		state.effectiveToolSet[name] = struct{}{}
		if !slices.Contains(loaded, name) {
			loaded = append(loaded, name)
		}
	}
	encoded, err := json.Marshal(map[string]any{"loaded": loaded})
	return string(encoded), err
}

func toolLoadingDependencies(name string) []string {
	switch name {
	case "service_spec_get", "service_webroute_ping":
		return []string{serviceListToolName}
	case "service_health_get", "service_task_list", "service_logs_get",
		"get_service_resource_profile", dockerEventListToolName:
		return []string{deploymentListToolName, "deployment_get"}
	case alertListToolName:
		return []string{"alert_get", "deployment_get", "postmortem_generate"}
	case deploymentListToolName:
		return []string{"deployment_get"}
	case deploymentGetToolName:
		return []string{deploymentListToolName}
	case deploymentTimelineToolName:
		return []string{deploymentListToolName, "deployment_get"}
	case "postmortem_generate":
		return []string{"alert_list", "alert_get", "deployment_get"}
	case "git_repository_diagnostics":
		return []string{"alert_get"}
	default:
		return nil
	}
}

func (g *graph) prepareLoadedOperation(
	ctx context.Context, state *graphExecutionState, call llm.ToolCall, batchSize int,
) (string, bool, error) {
	if _, ok := state.effectiveToolSet[operationPrepareName]; !ok {
		return "", false, errors.New("load operation_prepare before calling it")
	}
	if batchSize != 1 {
		return "", false, errors.New("operation_prepare must be called alone")
	}
	var intent OperationIntent
	if err := json.Unmarshal([]byte(call.Arguments), &intent, json.RejectUnknownMembers(true)); err != nil {
		return "", false, errors.New("invalid operation intent")
	}
	definition, ok := g.toolDefinition(string(intent.Type))
	if !ok || !definition.Writable {
		return "", false, errors.New("unsupported operation")
	}
	if err := validateOperationIntent(&intent); err != nil {
		return "", false, err
	}
	if len(g.allowedToolSet) > 0 {
		if _, allowed := g.allowedToolSet[string(intent.Type)]; !allowed {
			return "", false, errors.New("operation is disallowed")
		}
	}
	if state.readOnly {
		state.operationTurn.blocked = &blockedOperation{restriction: ChatRestrictionReadOnly, operation: intent.Type}
		state.answer = g.config.Localizer.Text("chat.read_only_operation")
	} else {
		if parseConfirmation(state.userMessage) == confirmationAffirmative {
			state.answer = g.config.Localizer.Text("operation.none_pending")
			state.terminalTool = operationPrepareName
			return "", false, errors.New("no pending operation to confirm")
		}
		if intent.Target != "" &&
			!strings.Contains(strings.ToLower(state.userMessage), strings.ToLower(intent.Target)) {
			return "", false, errors.New("target must be copied literally from the current user message; " +
				"do not expand a short name using retrieved context. The backend resolves ambiguity. " +
				"Use an empty target if the user did not name one")
		}
		answer, usage := state.operationTurn.startPendingOperation(ctx, intent)
		state.answer = answer
		state.usage.Add(usage)
	}
	state.terminalTool = operationPrepareName
	return state.answer, false, nil
}

// operationBlockedDefinition reports a refusal without preparing or executing an operation.
func operationBlockedDefinition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name: operationBlockedName,
		Description: "Report a requested mutation that cannot be performed in this read-only chat. " +
			"No action is prepared or executed.",
		ParametersJSONSchema: map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"type"},
			"properties": map[string]any{"type": map[string]any{"type": "string", "enum": []string{
				string(OperationServiceRestart), string(OperationServiceReplicasSet),
				string(OperationServiceSelfHealEnable), string(OperationServiceSelfHealDisable),
				string(OperationServiceImagePin), string(OperationDeploySync),
				string(OperationSyncPauseSet), string(OperationSyncPauseResume),
			}}},
		},
	}
}

func (g *graph) reportBlockedOperation(
	state *graphExecutionState, arguments string, batchSize int,
) (string, bool, error) {
	if !state.readOnly || batchSize != 1 {
		return "", false, errors.New("operation_blocked is available only as a single call in read-only chats")
	}
	var request struct {
		Type OperationType `json:"type"`
	}
	if err := json.Unmarshal([]byte(arguments), &request, json.RejectUnknownMembers(true)); err != nil {
		return "", false, errors.New("invalid blocked operation type")
	}
	switch request.Type {
	case OperationServiceRestart, OperationServiceReplicasSet, OperationServiceSelfHealEnable,
		OperationServiceSelfHealDisable, OperationServiceImagePin, OperationDeploySync,
		OperationSyncPauseSet, OperationSyncPauseResume:
	default:
		return "", false, errors.New("unsupported operation type")
	}
	state.operationTurn.blocked = &blockedOperation{restriction: ChatRestrictionReadOnly, operation: request.Type}
	state.answer = g.config.Localizer.Text("chat.read_only_operation")
	state.terminalTool = operationBlockedName
	return state.answer, false, nil
}
