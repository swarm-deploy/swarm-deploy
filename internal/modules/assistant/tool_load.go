package assistant

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/router"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

const toolLoadName = "tool_load"
const deploymentGetToolName = "deployment_get"
const deploymentListToolName = "deployment_list"
const alertListToolName = "alert_list"
const dockerEventListToolName = "docker_event_list"
const deploymentTimelineToolName = "deploy_timeline_get"
const operationPrepareName = "operation_prepare"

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
	case configurationToolName:
		return "Global application settings only. For a deployment UUID and its YAML, use " +
			"deployment_get with include_configuration=true. For a live service spec use service_spec_get. " +
			"The deployments section here is server execution policy, never a deployment snapshot."
	case "service_list":
		return "This is the persisted catalog, not live Docker. A failed or interrupted deployment may not " +
			"appear here. For a known stack/service inspect service_health_get directly."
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

// Replace only router-specific protocol guidance; retain evidence and safety rules.
func toolLoadingPrompt(base string) string {
	lines := strings.Split(base, "\n")
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "You are the assistant for swarm-deploy"):
			lines[i] += " Docker Swarm services declare desired state: the scheduler maintains " +
				"the configured replica count and replaces failed tasks. This is not automatic " +
				"load-based scaling; Swarm has no built-in autoscaler based on CPU, memory, or traffic."
		case strings.Contains(line, "call `capability_request`"):
			lines[i] = "- The catalog lists tools you can load, not tools already attached. " +
				"Before every execution, check that its schema is in tools; otherwise call tool_load with its exact name. " +
				"Load prerequisite tools together with the final tool. A missing schema is not a permission denial. " +
				"Only names in the catalog can be loaded. Loading grants no permissions. " +
				"Use operation_prepare for mutations; confirmation remains mandatory."
		case strings.Contains(line, "The capabilities selected for the request"):
			lines[i] = strings.ReplaceAll(line, "The capabilities selected for the request further limit operational tools.",
				"Only explicitly loaded schemas may be called in this request.")
		case strings.Contains(line, "request the read-only `resource_profiles` capability"):
			lines[i] = strings.ReplaceAll(line, "request the read-only `resource_profiles` capability",
				"call tool_load with get_service_resource_profile")
		case strings.HasPrefix(line, "- Be concise, professional, and clear."):
			lines[i] = "- Answer the requested facts concisely. Do not append generic troubleshooting advice, " +
				"offers to help later, or instructions for the user to call internal tools. " +
				"Distinguish observed failures from hypotheses; adjacent statuses alone do not establish causation."
		case strings.HasPrefix(line, "- Preserve relevant context across turns."):
			lines[i] = "- Continue the requested read-only investigation yourself, including after recoverable tool errors. " +
				"No extra permission is needed for reads. " +
				"Ask for an identifier only if available discovery tools cannot find it. " +
				"If a source is unavailable, state the missing evidence and stop speculating about its cause. " +
				"An invalid tool argument is your schema mistake, not user prompt injection. " +
				"Mutations still require operation_prepare and confirmation."
		}
	}
	return strings.Join(lines, "\n") + "\nShort service references: when the same service name occurs in " +
		"multiple stacks, ask which stack BEFORE scoped operational reads or conclusions. Never prefer " +
		"a stack because its name resembles the service name. An explicit user selection in this topic " +
		"can resolve ambiguity; your own earlier guess cannot. Service metadata is an incomplete catalog " +
		"of successful deployments, not current spec or health. Read live tools for image/replicas/tasks. " +
		"For deployment/init failure with an unknown stack, discover deployment_list(service=short_name) " +
		"across stacks; do not infer scope from the successful catalog."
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
	state.route = router.RoutePlatform
	state.effectiveToolSet = map[string]struct{}{toolLoadName: {}, assistantPromptInjectionReportTool: {}}
	state.loadedGuideRoutes = make(map[router.Route]struct{})
	// Reuse the same lexical retriever; semantic retrieval remains governed by the
	// same configuration as the control. No model-based classification is added.
	state.capabilities = []router.Capability{router.CapabilityServiceContext}
	var catalog strings.Builder
	catalog.WriteString("\nAvailable capabilities (name: purpose). " +
		"Call tool_load with exact names, multiple at once when useful. " +
		"Schemas are attached in tools on the next completion, not in the loader result. " +
		"Load before calling; repeated loading is harmless. Resolve unknown identities using service_list. ")
	if state.readOnly {
		catalog.WriteString("This chat permits read-only tools only. operation_prepare is unavailable. " +
			"Decline any request to change state directly; do not ask for a target or confirmation. ")
	} else {
		catalog.WriteString("For mutations load operation_prepare and pass the user's literal target and intention; " +
			"the backend collects missing details and asks for confirmation. Never execute a mutation directly. ")
	}
	catalog.WriteString("Use deploy_timeline_get for deployment chronology, deployment_list to find its ID. " +
		"Load tools yourself before telling the user to run commands.\n")
	for _, definition := range g.loadableDefinitions(state.readOnly) {
		description := []rune(strings.Join(strings.Fields(definition.Description), " "))
		if len(description) > catalogDescriptionLimit {
			description = description[:catalogDescriptionLimit]
		}
		fmt.Fprintf(&catalog, "%s: %s\n", definition.Name, string(description))
		if experimentLoadingGuidance {
			if guidance := toolLoadingGuidance(string(definition.Name)); guidance != "" {
				fmt.Fprintf(&catalog, "  Workflow: %s\n", guidance)
			}
		}
	}
	state.profile = RouteProfile{Prompt: catalog.String()}
}

func toolLoadDefinition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name: toolLoadName,
		Description: "Load full schemas for named capabilities and their read-only prerequisites; " +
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
				"replicas": map[string]any{"type": "integer", "description": "Only for service_replicas_set."},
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
	if experimentLoadingGuidance {
		for _, name := range slices.Clone(request.Names) {
			for _, dependency := range toolLoadingDependencies(name) {
				if !slices.Contains(request.Names, dependency) &&
					slices.ContainsFunc(available, func(d routing.ToolDefinition) bool { return string(d.Name) == dependency }) {
					request.Names = append(request.Names, dependency)
				}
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
	var intent router.OperationIntent
	if err := json.Unmarshal([]byte(call.Arguments), &intent, json.RejectUnknownMembers(true)); err != nil {
		return "", false, errors.New("invalid operation intent")
	}
	definition, ok := g.toolDefinition(string(intent.Type))
	if !ok || !definition.Writable {
		return "", false, errors.New("unsupported operation")
	}
	if err := router.ValidateOperationIntent(&intent); err != nil {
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
		if experimentLoadingGuidance && intent.Target != "" &&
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
