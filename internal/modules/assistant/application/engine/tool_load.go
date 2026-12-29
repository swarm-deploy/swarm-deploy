package engine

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

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/operations"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

const (
	catalogDescriptionLimit = 140
	// MaxToolLoadCallsPerTurn bounds how many tool_load calls can run in a single turn.
	MaxToolLoadCallsPerTurn = 3
	maxToolsPerLoadCall     = 12
	defaultToolCacheTTL     = time.Hour
)

const (
	// ToolLoadToolName is the meta-tool name used to attach extended tool schemas on demand.
	ToolLoadToolName = "tool_load"
	// OperationPrepareToolName is the meta-tool name used to stage a user-confirmed mutation.
	OperationPrepareToolName = "operation_prepare"
	// OperationBlockedToolName is the meta-tool name used to report a blocked mutation in read-only chats.
	OperationBlockedToolName = "operation_blocked"
)

var errToolSchemaNotLoaded = errors.New("tool schema is not loaded")

// Describe the diagnostic question without advertising individual tools that
// the installation may have disabled. Only permitted categories are rendered.
var categoryDescriptions = map[string]string{
	"cluster":     "Swarm nodes, networks, plugins and secret metadata.",
	"cron":        "Scheduled jobs, missed runs and execution history.",
	"deployments": "Release history and GitOps sync pauses.",
	"events":      "Platform event history and Docker lifecycle details.",
	"git":         "Repository access, revisions and configuration changes.",
	"incidents":   "Alert details, investigation artifacts and recommendations.",
	"network":     "Current DNS, TLS and HTTP reachability from swarm-deploy.",
	"platform":    "Installation settings, time, internal metrics and notification delivery.",
	"registry":    "Available image versions and upstream releases.",
	"resources":   "CPU and memory pressure, usage history and sizing.",
	"services":    "Service inventory, dependencies and individual task logs.",
	"storage":     "Disk capacity, filesystems and local volumes.",
	"traces":      "Investigate slow HTTP requests, API latency, timeouts, HTTP 5xx and time spent inside a request.",
}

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

func unloadedToolBatchKey(state *executionState, calls []domain.ModelToolCall) string {
	unloaded := make([]string, 0, len(calls))
	for _, call := range calls {
		if _, ok := state.effectiveToolSet[call.Name]; !ok {
			unloaded = append(unloaded, call.Name)
		}
	}
	slices.Sort(unloaded)
	return strings.Join(unloaded, ",")
}

func (e *Engine) allowedReadDefinitions() []routing.ToolDefinition {
	reportTool := string(config.AssistantToolNameAssistantPromptInjectionReport)
	definitions := make([]routing.ToolDefinition, 0, len(e.tools.Definitions()))
	for _, definition := range e.tools.Definitions() {
		if definition.Writable {
			continue
		}
		name := string(definition.Name)
		if len(e.allowedToolSet) > 0 && name != reportTool {
			if _, ok := e.allowedToolSet[name]; !ok {
				continue
			}
		}
		definitions = append(definitions, definition)
	}
	return definitions
}

func (e *Engine) allowedWritableOperations() []string {
	allowed := make([]string, 0)
	for _, definition := range e.tools.Definitions() {
		if !definition.Writable {
			continue
		}
		name := string(definition.Name)
		if len(e.allowedToolSet) > 0 {
			if _, ok := e.allowedToolSet[name]; !ok {
				continue
			}
		}
		allowed = append(allowed, name)
	}
	return allowed
}

// initializeToolLoading attaches core tools directly and builds a compact, self-describing
// catalog for extended tools that can be loaded on demand via tool_load.
func (e *Engine) initializeToolLoading(state *executionState) {
	reportTool := string(config.AssistantToolNameAssistantPromptInjectionReport)
	state.effectiveToolSet = map[string]struct{}{
		reportTool: {},
	}
	state.loadableToolSet = make(map[string]struct{})
	state.extendedByCategory = make(map[string][]string)

	if state.readOnly {
		state.effectiveToolSet[OperationBlockedToolName] = struct{}{}
	} else if len(e.allowedWritableOperations()) > 0 {
		state.effectiveToolSet[OperationPrepareToolName] = struct{}{}
	}

	var extended []routing.ToolDefinition
	for _, definition := range e.allowedReadDefinitions() {
		name := string(definition.Name)
		if name == reportTool {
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
		for _, cachedName := range e.loadedTools.get(state.operationTurn.ConversationID()) {
			if _, ok := state.loadableToolSet[cachedName]; ok {
				state.effectiveToolSet[cachedName] = struct{}{}
			}
		}
	}

	if len(extended) == 0 {
		state.toolCatalog = ""
		return
	}

	state.effectiveToolSet[ToolLoadToolName] = struct{}{}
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
		if description := categoryDescriptions[cat]; description != "" {
			catalog.WriteString(description + "\n")
		}
		defs := byCategory[cat]
		slices.SortFunc(defs, func(a, b routing.ToolDefinition) int {
			return strings.Compare(string(a.Name), string(b.Name))
		})
		for _, def := range defs {
			fmt.Fprintf(&catalog, "- %s: %s\n", def.Name, catalogDescription(def.Description))
		}
	}
	return strings.TrimSpace(catalog.String())
}

// Prefer complete sentences. Keep the full instructions in the loaded schema.
func catalogDescription(description string) string {
	text := strings.Join(strings.Fields(description), " ")
	runes := []rune(text)
	if len(runes) <= catalogDescriptionLimit {
		return text
	}
	prefix := string(runes[:catalogDescriptionLimit+1])
	if end := strings.LastIndex(prefix, ". "); end >= 0 {
		return prefix[:end+1]
	}
	prefix = string(runes[:catalogDescriptionLimit-1])
	if end := strings.LastIndexByte(prefix, ' '); end > 0 {
		prefix = prefix[:end]
	}
	return prefix + "…"
}

func toolLoadDefinition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name: ToolLoadToolName,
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

func (e *Engine) operationPrepareDefinition() routing.ToolDefinition {
	allowedOps := e.allowedWritableOperations()
	return routing.ToolDefinition{
		Name: OperationPrepareToolName,
		Description: "Prepare a supported state-changing operation for deterministic target validation " +
			"and explicit user confirmation. No mutation is executed until the user confirms. " +
			"Provide stack and service separately when known, or target when ambiguous/short. " +
			"Supported operations: " + strings.Join(allowedOps, ", "),
		ParametersJSONSchema: map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"type"},
			"properties": map[string]any{
				"type": map[string]any{"type": "string", "enum": allowedOps},
				"stack": map[string]any{
					"type":        "string",
					"description": "Explicit Compose stack name when known.",
				},
				"service": map[string]any{
					"type":        "string",
					"description": "Explicit Compose service name when known.",
				},
				"target": map[string]any{
					"type": "string",
					"description": "Short or unresolved target string (or Cron job ID) when stack/service are not both known. " +
						"For cron_job_start, pass job_id in target, stack + short service name, or a stack/service hint.",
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

func (e *Engine) executeToolLoad(state *executionState, arguments string) (string, error) {
	if state.toolLoadCalls >= MaxToolLoadCallsPerTurn {
		delete(state.effectiveToolSet, ToolLoadToolName)
		return "", errors.New("tool_load limit reached for this turn; proceed with currently attached tools")
	}
	state.toolLoadCalls++
	if state.toolLoadCalls >= MaxToolLoadCallsPerTurn {
		delete(state.effectiveToolSet, ToolLoadToolName)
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
		e.loadedTools.add(state.operationTurn.ConversationID(), resolved)
	}
	encoded, err := json.Marshal(map[string]any{"loaded": resolved})
	return string(encoded), err
}

func resolveToolLoadNames(state *executionState, names []string) ([]string, error) {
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

func expandToolLoadName(state *executionState, name string) ([]string, bool) {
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

func (e *Engine) prepareLoadedOperation(
	ctx context.Context, state *executionState, call domain.ModelToolCall, batchSize int,
) (string, error) {
	if _, ok := state.effectiveToolSet[OperationPrepareToolName]; !ok {
		return "", errors.New("operation_prepare is unavailable")
	}
	if batchSize != 1 {
		return "", errors.New("operation_prepare must be called alone")
	}
	var intent operations.OperationIntent
	if err := json.Unmarshal([]byte(call.Arguments), &intent, json.RejectUnknownMembers(true)); err != nil {
		return "", errors.New("invalid operation intent")
	}
	definition, ok := e.toolDefinition(string(intent.Type))
	if !ok || !definition.Writable {
		return "", errors.New("unsupported operation")
	}
	if err := operations.ValidateIntent(&intent); err != nil {
		return "", err
	}
	if len(e.allowedToolSet) > 0 {
		if _, allowed := e.allowedToolSet[string(intent.Type)]; !allowed {
			return "", errors.New("operation is disallowed")
		}
	}
	if state.readOnly {
		state.operationTurn.SetBlocked(domain.ChatRestrictionReadOnly, intent.Type)
		state.answer = e.config.Localizer.Text("chat.read_only_operation")
		state.terminalTool = OperationPrepareToolName
		return state.answer, nil
	}
	if operations.IsAffirmativeReply(state.question.Content) {
		state.answer = e.config.Localizer.Text("operation.none_pending")
		state.terminalTool = OperationPrepareToolName
		return state.answer, nil
	}
	answer, usage := state.operationTurn.StartPending(ctx, intent)
	state.answer = answer
	state.usage.Add(usage)
	state.terminalTool = OperationPrepareToolName
	return state.answer, nil
}

// operationBlockedDefinition reports a refusal without preparing or executing an operation.
func operationBlockedDefinition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name: OperationBlockedToolName,
		Description: "Report a requested state-changing operation that cannot be performed in this read-only chat. " +
			"No action is prepared or executed.",
		ParametersJSONSchema: map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"type"},
			"properties": map[string]any{"type": map[string]any{"type": "string", "enum": []string{
				string(operations.OperationServiceRestart), string(operations.OperationServiceReplicasSet),
				string(operations.OperationServiceSelfHealEnable), string(operations.OperationServiceSelfHealDisable),
				string(operations.OperationServiceImagePin), string(operations.OperationDeploySync),
				string(operations.OperationSyncPauseSet), string(operations.OperationSyncPauseResume),
				string(operations.OperationCronJobStart),
			}}},
		},
	}
}

func (e *Engine) reportBlockedOperation(
	state *executionState, arguments string, batchSize int,
) (string, error) {
	if !state.readOnly || batchSize != 1 {
		return "", errors.New("operation_blocked is available only as a single call in read-only chats")
	}
	var request struct {
		Type operations.OperationType `json:"type"`
	}
	if err := json.Unmarshal([]byte(arguments), &request, json.RejectUnknownMembers(true)); err != nil {
		return "", errors.New("invalid blocked operation type")
	}
	switch request.Type {
	case operations.OperationServiceRestart, operations.OperationServiceReplicasSet,
		operations.OperationServiceSelfHealEnable, operations.OperationServiceSelfHealDisable,
		operations.OperationServiceImagePin, operations.OperationDeploySync,
		operations.OperationSyncPauseSet, operations.OperationSyncPauseResume,
		operations.OperationCronJobStart:
	default:
		return "", errors.New("unsupported operation type")
	}
	state.operationTurn.SetBlocked(domain.ChatRestrictionReadOnly, request.Type)
	state.answer = e.config.Localizer.Text("chat.read_only_operation")
	state.terminalTool = OperationBlockedToolName
	return state.answer, nil
}
