package assistant

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

const (
	catalogDescriptionLimit = 140
	maxToolLoadCallsPerTurn = 3
	maxToolsPerLoadCall     = 12
	defaultToolCacheTTL     = time.Hour
)

const (
	toolLoadName               = "tool_load"
	operationPrepareName       = "operation_prepare"
	operationBlockedName       = "operation_blocked"
	deploymentGetToolName      = "deployment_get"
	deploymentListToolName     = "deployment_list"
	alertListToolName          = "alert_list"
	serviceListToolName        = "service_list"
	dockerEventListToolName    = "docker_event_list"
	deploymentTimelineToolName = "deploy_timeline_get"
	incidentContextToolName    = "incident_context_get"
	targetResolveToolName      = "target_resolve"
)

var errToolSchemaNotLoaded = errors.New("tool schema is not loaded")

// loadedToolCache retains extended tools loaded earlier in a conversation so follow-up turns
// do not repeat tool_load roundtrips.
type loadedToolCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	now     func() time.Time
	entries map[string]loadedToolEntry
}

type loadedToolEntry struct {
	names     map[string]struct{}
	expiresAt time.Time
}

func newLoadedToolCache(ttl time.Duration) *loadedToolCache {
	if ttl <= 0 {
		ttl = defaultToolCacheTTL
	}
	return &loadedToolCache{
		ttl:     ttl,
		now:     time.Now,
		entries: make(map[string]loadedToolEntry),
	}
}

func (c *loadedToolCache) get(conversationID string) []string {
	if c == nil || conversationID == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[conversationID]
	if !ok {
		return nil
	}
	if !entry.expiresAt.After(c.now()) {
		delete(c.entries, conversationID)
		return nil
	}
	return slices.Collect(maps.Keys(entry.names))
}

func (c *loadedToolCache) add(conversationID string, names []string) {
	if c == nil || conversationID == "" || len(names) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for id, entry := range c.entries {
		if !entry.expiresAt.After(now) {
			delete(c.entries, id)
		}
	}
	entry, ok := c.entries[conversationID]
	if !ok {
		entry = loadedToolEntry{names: make(map[string]struct{}, len(names))}
	}
	for _, name := range names {
		entry.names[name] = struct{}{}
	}
	entry.expiresAt = now.Add(c.ttl)
	c.entries[conversationID] = entry
}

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

func (g *graph) allowedReadDefinitions() []routing.ToolDefinition {
	definitions := make([]routing.ToolDefinition, 0, len(g.tools.Definitions()))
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
	return definitions
}

func (g *graph) allowedWritableOperations() []string {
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
	return operations
}

// initializeToolLoading attaches core tools directly and builds a compact, self-describing
// catalog for extended tools that can be loaded on demand via tool_load.
func (g *graph) initializeToolLoading(state *graphExecutionState) {
	state.effectiveToolSet = map[string]struct{}{
		assistantPromptInjectionReportTool: {},
	}
	state.loadableToolSet = make(map[string]struct{})
	state.extendedByCategory = make(map[string][]string)

	if state.readOnly {
		state.effectiveToolSet[operationBlockedName] = struct{}{}
	} else if len(g.allowedWritableOperations()) > 0 {
		state.effectiveToolSet[operationPrepareName] = struct{}{}
	}

	var extended []routing.ToolDefinition
	for _, definition := range g.allowedReadDefinitions() {
		name := string(definition.Name)
		if name == assistantPromptInjectionReportTool {
			continue
		}
		if definition.Tier == routing.ToolTierCore {
			state.effectiveToolSet[name] = struct{}{}
			continue
		}
		state.loadableToolSet[name] = struct{}{}
		extended = append(extended, definition)
		cat := toolCategory(definition)
		state.extendedByCategory[cat] = append(state.extendedByCategory[cat], name)
	}

	// Restore extended tools already loaded earlier in this conversation.
	if state.operationTurn != nil {
		for _, cachedName := range g.loadedTools.get(state.operationTurn.conversationID) {
			if _, ok := state.loadableToolSet[cachedName]; ok {
				state.effectiveToolSet[cachedName] = struct{}{}
			}
		}
	}

	if len(extended) == 0 {
		state.toolCatalog = ""
		return
	}

	state.effectiveToolSet[toolLoadName] = struct{}{}
	state.toolCatalog = buildExtendedToolCatalog(extended)
}

func toolCategory(definition routing.ToolDefinition) string {
	if cat := strings.TrimSpace(definition.Category); cat != "" {
		return strings.ToLower(cat)
	}
	return "general"
}

func buildExtendedToolCatalog(extended []routing.ToolDefinition) string {
	byCategory := make(map[string][]routing.ToolDefinition)
	for _, def := range extended {
		cat := toolCategory(def)
		byCategory[cat] = append(byCategory[cat], def)
	}
	categories := slices.Collect(maps.Keys(byCategory))
	slices.Sort(categories)

	var catalog strings.Builder
	catalog.WriteString("## Extended tools (NOT attached yet — load via tool_load first)\n")
	catalog.WriteString("Do NOT call these tools directly before loading them — direct calls will fail. ")
	catalog.WriteString("Call `tool_load` with exact tool or category names first ")
	catalog.WriteString("to attach their schemas on the next step. ")
	catalog.WriteString("Loading does not consume a tool-execution round.\n")
	for _, cat := range categories {
		fmt.Fprintf(&catalog, "\n[%s]\n", cat)
		defs := byCategory[cat]
		slices.SortFunc(defs, func(a, b routing.ToolDefinition) int {
			return strings.Compare(string(a.Name), string(b.Name))
		})
		for _, def := range defs {
			desc := []rune(strings.Join(strings.Fields(def.Description), " "))
			if len(desc) > catalogDescriptionLimit {
				desc = desc[:catalogDescriptionLimit]
			}
			fmt.Fprintf(&catalog, "- %s: %s\n", def.Name, string(desc))
		}
	}
	return strings.TrimSpace(catalog.String())
}

func toolLoadDefinition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name: toolLoadName,
		Description: "Attach full JSON schemas for extended tools listed in the catalog. " +
			"Accepts exact tool names or category names (e.g. \"resources\", \"git\", \"network\", \"cluster\"). " +
			"Loading never executes tools or grants permissions.",
		ParametersJSONSchema: map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"names"},
			"properties": map[string]any{
				"names": map[string]any{
					"type":  "array",
					"items": map[string]any{"type": "string"},
				},
			},
		},
	}
}

func (g *graph) operationPrepareDefinition() routing.ToolDefinition {
	operations := g.allowedWritableOperations()
	return routing.ToolDefinition{
		Name: operationPrepareName,
		Description: "Prepare a supported state-changing operation for deterministic target validation " +
			"and explicit user confirmation. No mutation is executed until the user confirms. " +
			"Provide stack and service separately when known, or target when ambiguous/short. " +
			"Supported operations: " + strings.Join(operations, ", "),
		ParametersJSONSchema: map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"type"},
			"properties": map[string]any{
				"type": map[string]any{"type": "string", "enum": operations},
				"stack": map[string]any{
					"type":        "string",
					"description": "Explicit Compose stack name when known.",
				},
				"service": map[string]any{
					"type":        "string",
					"description": "Explicit Compose service name when known.",
				},
				"target": map[string]any{
					"type":        "string",
					"description": "Short or unresolved target string when stack/service are not both known.",
				},
				"replicas": map[string]any{
					"type":        "integer",
					"description": "Desired replica count (for service_replicas_set or service-scoped sync_pause_set).",
				},
				"scope": map[string]any{
					"type":        "string",
					"enum":        []string{"stack", "service"},
					"description": "Only for sync_pause_set or sync_pause_resume.",
				},
				"expires_at": map[string]any{
					"type":        "string",
					"format":      "date-time",
					"description": "Optional RFC3339 expiration for sync_pause_set.",
				},
			},
		},
	}
}

func (g *graph) executeToolLoad(state *graphExecutionState, arguments string) (string, error) {
	if state.toolLoadCalls >= maxToolLoadCallsPerTurn {
		delete(state.effectiveToolSet, toolLoadName)
		return "", errors.New("tool_load limit reached for this turn; proceed with currently attached tools")
	}
	state.toolLoadCalls++
	if state.toolLoadCalls >= maxToolLoadCallsPerTurn {
		delete(state.effectiveToolSet, toolLoadName)
	}
	var request struct {
		Names []string `json:"names"`
	}
	if err := json.Unmarshal([]byte(arguments), &request, json.RejectUnknownMembers(true)); err != nil {
		return "", errors.New("tool_load expects names as an array of exact tool names or category names")
	}
	if len(request.Names) == 0 || len(request.Names) > maxToolsPerLoadCall {
		return "", fmt.Errorf("load between 1 and %d names", maxToolsPerLoadCall)
	}

	resolved, err := resolveToolLoadNames(state, request.Names)
	if err != nil {
		return "", err
	}

	for _, name := range resolved {
		state.effectiveToolSet[name] = struct{}{}
	}
	if state.operationTurn != nil {
		g.loadedTools.add(state.operationTurn.conversationID, resolved)
	}
	encoded, err := json.Marshal(map[string]any{"loaded": resolved})
	return string(encoded), err
}

func resolveToolLoadNames(state *graphExecutionState, names []string) ([]string, error) {
	resolved := make([]string, 0, len(names))
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		matched, ok := expandToolLoadName(state, name)
		if !ok {
			return nil, fmt.Errorf("tool or category %q is unavailable or disallowed", name)
		}
		for _, item := range matched {
			if !slices.Contains(resolved, item) {
				resolved = append(resolved, item)
			}
		}
	}
	if len(resolved) == 0 {
		return nil, errors.New("no valid tool names provided")
	}
	return resolved, nil
}

func expandToolLoadName(state *graphExecutionState, name string) ([]string, bool) {
	if _, alreadyAttached := state.effectiveToolSet[name]; alreadyAttached {
		return []string{name}, true
	}
	if _, loadable := state.loadableToolSet[name]; loadable {
		return []string{name}, true
	}
	if catTools, isCategory := state.extendedByCategory[strings.ToLower(name)]; isCategory {
		return catTools, true
	}
	return nil, false
}

func (g *graph) prepareLoadedOperation(
	ctx context.Context, state *graphExecutionState, call llm.ToolCall, batchSize int,
) (string, bool, error) {
	if _, ok := state.effectiveToolSet[operationPrepareName]; !ok {
		return "", false, errors.New("operation_prepare is unavailable")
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
		state.terminalTool = operationPrepareName
		return state.answer, false, nil
	}
	if parseConfirmation(state.userMessage) == confirmationAffirmative {
		state.answer = g.config.Localizer.Text("operation.none_pending")
		state.terminalTool = operationPrepareName
		return state.answer, false, nil
	}
	answer, usage := state.operationTurn.startPendingOperation(ctx, intent)
	state.answer = answer
	state.usage.Add(usage)
	state.terminalTool = operationPrepareName
	return state.answer, false, nil
}

// operationBlockedDefinition reports a refusal without preparing or executing an operation.
func operationBlockedDefinition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name: operationBlockedName,
		Description: "Report a requested state-changing operation that cannot be performed in this read-only chat. " +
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
