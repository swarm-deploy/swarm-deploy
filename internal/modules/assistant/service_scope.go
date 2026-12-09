package assistant

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
)

const serviceScopeClarification = "service_scope_clarification"

// Restrict only this request's schema; the shared catalog still supports explicit
// stack queries. Pagination remains available until discovery is complete.
func restrictCatalogDiscoverySchema(tools []llm.Tool) {
	for i := range tools {
		if tools[i].Name != serviceListToolName {
			continue
		}
		original, ok := tools[i].ParametersJSONSchema.(map[string]any)
		if !ok {
			continue
		}
		schema := maps.Clone(original)
		properties, _ := schema["properties"].(map[string]any)
		properties = maps.Clone(properties)
		delete(properties, "stack")
		schema["properties"] = properties
		schema["additionalProperties"] = false
		tools[i].ParametersJSONSchema = schema
		tools[i].Description += " Scope discovery requires an unfiltered catalog: omit stack, " +
			"and follow next_offset until has_more=false."
	}
}

// ambiguousReadTargets prevents a model-selected stack from resolving a duplicate
// catalog name. This validates scope only; it neither loads nor authorizes tools.
func ambiguousReadTargets(state *graphExecutionState, call llm.ToolCall) []string {
	if _, loaded := state.effectiveToolSet[call.Name]; !loaded {
		return nil
	}
	var args map[string]any
	if json.Unmarshal([]byte(call.Arguments), &args) != nil {
		return nil
	}
	if call.Name == deploymentGetToolName && alertReferencesDeployment(state, args) {
		// Reading the exact deployment linked by an observed incident is part of
		// discovery, not selecting a duplicate service for runtime operations.
		return nil
	}
	userText := strings.ToLower(state.userMessage)
	for _, turn := range state.history {
		if turn.Role == "user" {
			userText += "\n" + strings.ToLower(turn.Content)
		}
	}
	for name, stacks := range readScopeGroups(state) {
		slices.Sort(stacks)
		stacks = slices.Compact(stacks)
		if len(stacks) <= 1 {
			continue
		}
		if args["service"] == name && args["stack"] == nil &&
			!slices.ContainsFunc(stacks, func(stack string) bool { return mentionsScope(userText, stack, name) }) {
			return qualifiedScopeTargets(stacks, name)
		}
		if slices.ContainsFunc(stacks, func(stack string) bool {
			return !mentionsScope(userText, stack, name) &&
				(scopedReadArguments(args, stack, name) || scopedDeploymentArgument(state, args, stack, userText))
		}) {
			return qualifiedScopeTargets(stacks, name)
		}
	}
	return nil
}

func alertReferencesDeployment(state *graphExecutionState, args map[string]any) bool {
	id, _ := args["id"].(string)
	if id == "" {
		return false
	}
	calls := slices.Clone(state.toolCalls)
	for _, turn := range state.history {
		calls = append(calls, turn.ToolCalls...)
	}
	for _, call := range calls {
		if call.Error != "" || (call.Name != alertListToolName && call.Name != "alert_get") {
			continue
		}
		var result struct {
			Alerts          []scopeAlert `json:"alerts"`
			DiscoveryAlerts []scopeAlert `json:"discovery_alerts"`
			Alert           scopeAlert   `json:"alert"`
		}
		if json.Unmarshal([]byte(call.Result), &result) != nil {
			continue
		}
		alerts := result.Alerts
		alerts = append(alerts, result.DiscoveryAlerts...)
		alerts = append(alerts, result.Alert)
		if slices.ContainsFunc(alerts, func(alert scopeAlert) bool { return alert.ID != "" && alert.DeploymentID == id }) {
			return true
		}
	}
	return false
}

type scopeAlert struct {
	// ID identifies an observed persisted incident.
	ID string `json:"id"`
	// DeploymentID identifies the exact deployment linked by that incident.
	DeploymentID string `json:"deployment_id"`
}

func readScopeGroups(state *graphExecutionState) map[string][]string {
	groups := make(map[string][]string)
	for _, service := range state.relevantServices {
		groups[service.Name] = append(groups[service.Name], service.Stack)
	}
	calls := slices.Clone(state.toolCalls)
	for _, turn := range state.history {
		calls = append(calls, turn.ToolCalls...)
	}
	for _, call := range calls {
		if call.Error != "" {
			continue
		}
		if call.Name == serviceListToolName {
			var page serviceScopePage
			if json.Unmarshal([]byte(call.Result), &page) != nil {
				continue
			}
			for _, service := range page.Services {
				groups[service.Name] = append(groups[service.Name], service.Stack)
			}
			continue
		}
		if call.Name != deploymentListToolName {
			continue
		}
		var args struct {
			Service string `json:"service"`
			Stack   string `json:"stack"`
		}
		var result struct {
			Deployments []scopeDeployment `json:"deployments"`
		}
		if json.Unmarshal([]byte(call.Arguments), &args) != nil || args.Service == "" || args.Stack != "" ||
			json.Unmarshal([]byte(call.Result), &result) != nil {
			continue
		}
		for _, deployment := range result.Deployments {
			groups[args.Service] = append(groups[args.Service], deployment.Stack)
		}
	}
	return groups
}

type scopeDeployment struct {
	// ID identifies a persisted deployment.
	ID string `json:"id"`
	// Stack identifies its stack.
	Stack string `json:"stack"`
}

func qualifiedScopeTargets(stacks []string, name string) []string {
	targets := make([]string, 0, len(stacks))
	for _, candidate := range stacks {
		targets = append(targets, candidate+"/"+name)
	}
	return targets
}

func scopedDeploymentArgument(state *graphExecutionState, args map[string]any, stack, userText string) bool {
	id, _ := args["deployment_id"].(string)
	if id == "" {
		id, _ = args["id"].(string)
	}
	if id == "" || strings.Contains(userText, strings.ToLower(id)) {
		return false
	}
	calls := slices.Clone(state.toolCalls)
	for _, turn := range state.history {
		calls = append(calls, turn.ToolCalls...)
	}
	return deploymentStackFromEvidence(calls, id) == stack
}

func deploymentStackFromEvidence(calls []conversation.ToolCall, id string) string {
	for _, call := range calls {
		if call.Name != deploymentListToolName || call.Error != "" {
			continue
		}
		var result struct {
			Deployments []scopeDeployment `json:"deployments"`
		}
		if json.Unmarshal([]byte(call.Result), &result) != nil {
			continue
		}
		for _, deployment := range result.Deployments {
			if deployment.ID == id {
				return deployment.Stack
			}
		}
	}
	return ""
}

func scopedReadArguments(args map[string]any, stack, service string) bool {
	stackMatches := false
	for _, key := range []string{"stack", "stack_name"} {
		if args[key] == stack {
			stackMatches = true
		}
	}
	stacks, _ := args["stack_names"].([]any)
	stackMatches = stackMatches || slices.Contains(stacks, any(stack))
	hasService := false
	matchesService := func(value any) bool {
		name, _ := value.(string)
		if name == "" {
			return false
		}
		hasService = true
		return name == stack+"_"+service || name == stack+"/"+service || (stackMatches && name == service)
	}
	for _, key := range []string{"service", "service_name", "resource_id"} {
		if matchesService(args[key]) {
			return true
		}
	}
	values, _ := args["service_names"].([]any)
	for _, value := range values {
		if matchesService(value) {
			return true
		}
	}
	return !hasService && stackMatches
}

// RAG alone cannot establish identity. A complete catalog can establish a current
// runtime target, but does not replace cross-stack discovery of failed deployments.
func unverifiedReadScope(state *graphExecutionState, call llm.ToolCall) error {
	if _, loaded := state.effectiveToolSet[call.Name]; !loaded {
		return nil
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
		return err
	}
	if call.Name == serviceListToolName && state.scopeDiscoveryRequired {
		if stack, _ := args["stack"].(string); stack != "" {
			return fmt.Errorf("scope discovery requires an unfiltered service_list: omit stack, " +
				"start with {}, then follow next_offset until has_more=false")
		}
	}
	userText := strings.ToLower(state.userMessage)
	var calls []conversation.ToolCall
	for _, turn := range state.history {
		calls = append(calls, turn.ToolCalls...)
		if turn.Role == "user" {
			userText += "\n" + strings.ToLower(turn.Content)
		}
	}
	calls = append(calls, state.toolCalls...)
	if call.Name == dockerEventListToolName {
		if err := validateJournalServiceNames(state, args, userText); err != nil {
			return err
		}
	}
	for _, service := range state.relevantServices {
		if scopedReadArguments(args, service.Stack, service.Name) &&
			!mentionsScope(userText, service.Stack, service.Name) && !hasCrossStackEvidence(calls, service.Stack) &&
			(!isRuntimeServiceRead(call.Name) || !hasRuntimeServiceEvidence(calls, service.Stack, service.Name)) {
			if call.Name == alertListToolName {
				return fmt.Errorf("resource_id is an Alert Management identity, not a Docker service name. " +
					"Call alert_list without resource_id to discover actual incidents, then follow their deployment_id. " +
					"Do not construct resource IDs from catalog stack/service names")
			}
			return fmt.Errorf("target %q was inferred from retrieved context, not established by the user or discovery. %s",
				service.Stack+"/"+service.Name, readScopeDiscoveryGuidance(state, call.Name, service.Name))
		}
	}
	return nil
}

func readScopeDiscoveryGuidance(state *graphExecutionState, tool, service string) string {
	if _, available := state.loadableToolSet[serviceListToolName]; available &&
		(tool == serviceListToolName || isRuntimeServiceRead(tool)) {
		return "Load service_list and call it unfiltered with {}. Follow next_offset until has_more=false, " +
			"then retry this runtime read with the observed stack/service. " +
			"Ask for a target only if discovery finds duplicates or cannot establish it. " +
			"The catalog does not establish complete failed deployment history."
	}
	if _, available := state.loadableToolSet[deploymentListToolName]; available {
		return fmt.Sprintf("Load deployment_list and call it with service=%q and no stack/status filter. "+
			"Discover deployments across stacks before choosing a target", service)
	}
	if _, available := state.loadableToolSet[alertListToolName]; available {
		return "Load alert_list without resource_id to discover actual incidents across stacks; " +
			"follow observed deployment_id values. Ask for the exact target if incident evidence is insufficient."
	}
	return "Available tools cannot establish this inferred target. Ask the user for the exact stack/service."
}

func isRuntimeServiceRead(name string) bool {
	switch name {
	case "service_spec_get", "service_health_get", "service_task_list", "service_logs_get",
		"get_service_resource_profile", "service_webroute_ping":
		return true
	default:
		return false
	}
}

type serviceScopePage struct {
	// Services contains the catalog identities observed on this page.
	Services []struct {
		// Stack identifies the Docker stack.
		Stack string `json:"stack"`
		// Name identifies the service within its stack.
		Name string `json:"name"`
	} `json:"services"`
	// HasMore must be present to establish catalog completeness.
	HasMore *bool `json:"has_more"`
	// NextOffset links the next page of an unfiltered catalog read.
	NextOffset int `json:"next_offset"`
}

// Follow a complete successful chain from offset zero. A last page alone or a
// filtered catalog cannot establish uniqueness across stacks.
func hasRuntimeServiceEvidence(calls []conversation.ToolCall, stack, service string) bool {
	offset := 0
	found := false
	for _, call := range calls {
		if call.Name != serviceListToolName || call.Error != "" {
			continue
		}
		var args struct {
			Stack  string `json:"stack"`
			Offset int    `json:"offset"`
		}
		var page serviceScopePage
		if json.Unmarshal([]byte(call.Arguments), &args) != nil || args.Stack != "" || args.Offset != offset ||
			json.Unmarshal([]byte(call.Result), &page) != nil || page.HasMore == nil {
			continue
		}
		for _, item := range page.Services {
			found = found || (item.Stack == stack && item.Name == service)
		}
		if !*page.HasMore {
			return found
		}
		if page.NextOffset <= offset {
			return false
		}
		offset = page.NextOffset
	}
	return false
}

func validateJournalServiceNames(state *graphExecutionState, args map[string]any, userText string) error {
	known := make([]string, 0)
	groups := readScopeGroups(state)
	for service, stacks := range groups {
		for _, stack := range stacks {
			if stack == "" {
				known = append(known, service)
				continue
			}
			known = append(known, stack+"_"+service, stack+"/"+service)
		}
	}
	if len(known) == 0 {
		return nil
	}
	slices.Sort(known)
	known = slices.Compact(known)
	values, _ := args["service_names"].([]any)
	for _, value := range values {
		name, _ := value.(string)
		_, shortName := groups[name]
		if name == "" || slices.Contains(known, name) || (!shortName && strings.Contains(userText, strings.ToLower(name))) {
			continue
		}
		return fmt.Errorf("journal service filter %q is not an observed name or an explicit user identifier. "+
			"Use the exact stack/service pair from evidence, preserving punctuation; known identities: %s. "+
			"For a different historical service discover deployment_list first; do not infer absence from a guessed filter",
			name, strings.Join(known, ", "))
	}
	return nil
}

func hasCrossStackEvidence(calls []conversation.ToolCall, stack string) bool {
	for _, call := range calls {
		if call.Error != "" || (call.Name != deploymentListToolName && call.Name != alertListToolName) {
			continue
		}
		var args map[string]any
		if json.Unmarshal([]byte(call.Arguments), &args) != nil || args["stack"] != nil || args["resource_id"] != nil {
			continue
		}
		if scopeResultContainsStack(call.Result, stack) {
			return true
		}
	}
	return false
}

func scopeResultContainsStack(raw, stack string) bool {
	var result struct {
		Deployments []scopeDeployment `json:"deployments"`
		Alerts      []struct {
			ResourceID string `json:"resource_id"`
		} `json:"alerts"`
	}
	if json.Unmarshal([]byte(raw), &result) != nil {
		return false
	}
	if slices.ContainsFunc(result.Deployments, func(item scopeDeployment) bool { return item.Stack == stack }) {
		return true
	}
	for _, item := range result.Alerts {
		if item.ResourceID == stack || strings.HasPrefix(item.ResourceID, stack+"/") {
			return true
		}
	}
	return false
}

// mentionsScope recognizes an exact stack or full Swarm service identifier.
func mentionsScope(text, stack, service string) bool {
	for _, token := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '.'
	}) {
		token = strings.Trim(token, ".")
		if token == strings.ToLower(stack) || token == strings.ToLower(stack+"_"+service) {
			return true
		}
	}
	return false
}
