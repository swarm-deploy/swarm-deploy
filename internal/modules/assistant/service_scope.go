package assistant

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
)

const serviceScopeClarification = "service_scope_clarification"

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
	for _, call := range state.toolCalls {
		if call.Name != deploymentListToolName || call.Error != "" {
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
		stacks := make([]string, 0, len(result.Deployments))
		for _, deployment := range result.Deployments {
			stacks = append(stacks, deployment.Stack)
		}
		if len(stacks) > 0 {
			groups[args.Service] = append(groups[args.Service], stacks...)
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
	for _, key := range []string{"stack", "stack_name"} {
		if args[key] == stack {
			return true
		}
	}
	for _, key := range []string{"service", "service_name", "resource_id"} {
		if args[key] == stack+"_"+service || args[key] == stack+"/"+service {
			return true
		}
	}
	for _, key := range []string{"stack_names", "service_names"} {
		values, _ := args[key].([]any)
		for _, value := range values {
			if value == stack || value == stack+"_"+service || value == stack+"/"+service {
				return true
			}
		}
	}
	return false
}

// Catalog enrichment projects successful deployments only. A model must establish
// an inferred stack through a cross-stack source read rather than treating the
// sole retrieved catalog hit as a unique identity.
func unverifiedReadScope(state *graphExecutionState, call llm.ToolCall) error {
	if _, loaded := state.effectiveToolSet[call.Name]; !loaded {
		return nil
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
		return err
	}
	userText := strings.ToLower(state.userMessage)
	calls := slices.Clone(state.toolCalls)
	for _, turn := range state.history {
		calls = append(calls, turn.ToolCalls...)
		if turn.Role == "user" {
			userText += "\n" + strings.ToLower(turn.Content)
		}
	}
	if call.Name == dockerEventListToolName {
		if err := validateJournalServiceNames(state, args, userText); err != nil {
			return err
		}
	}
	for _, service := range state.relevantServices {
		if scopedReadArguments(args, service.Stack, service.Name) &&
			!mentionsScope(userText, service.Stack, service.Name) && !hasCrossStackEvidence(calls, service.Stack) {
			if call.Name == alertListToolName {
				return fmt.Errorf("resource_id is an Alert Management identity, not a Docker service name. " +
					"Call alert_list without resource_id to discover actual incidents, then follow their deployment_id. " +
					"Do not construct resource IDs from catalog stack/service names")
			}
			return fmt.Errorf("stack %q was inferred from an incomplete success-only catalog, "+
				"not established by the user or discovery. "+
				"First use deployment_list with service=%q and no stack/status filter, or alert_list without resource_id. "+
				"Read failures across stacks before choosing a target", service.Stack, service.Name)
		}
	}
	return nil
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
