package routing

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
)

type executionContextKey struct{}

// ExecutionContext contains trusted request-scoped values unavailable to the model.
type ExecutionContext struct {
	// ConversationID identifies the current assistant chat.
	ConversationID string
	// ToolCalls contains backend-observed results preceding this call in the current turn.
	ToolCalls []conversation.ToolCall
	// Investigated reports a successful incident-investigation tool in the current turn.
	Investigated bool
}

// WithExecutionContext attaches trusted assistant execution context to a tool call.
func WithExecutionContext(ctx context.Context, execution ExecutionContext) context.Context {
	return context.WithValue(ctx, executionContextKey{}, execution)
}

// ExecutionContextFrom returns trusted assistant execution context when available.
func ExecutionContextFrom(ctx context.Context) (ExecutionContext, bool) {
	execution, ok := ctx.Value(executionContextKey{}).(ExecutionContext)
	return execution, ok
}

// ToolTier controls whether a tool is attached by default or loaded on demand.
type ToolTier string

const (
	// ToolTierExtended lists a tool in the compact catalog for on-demand loading via tool_load.
	ToolTierExtended ToolTier = ""
	// ToolTierCore attaches the tool schema directly on the initial model turn when allowed.
	ToolTierCore ToolTier = "core"
)

// ToolDefinition describes an executable tool visible to the model.
type ToolDefinition struct {
	// Name is a unique tool name.
	Name config.AssistantToolName
	// Tier selects whether this tool is attached by default or loaded on demand.
	Tier ToolTier
	// Category groups extended tools in the compact catalog.
	Category string
	// Description is a short usage description.
	Description string
	// ParametersJSONSchema is a JSON schema object for tool arguments.
	ParametersJSONSchema map[string]any
	// Request describes a typed request payload shape used by the tool.
	Request any
	// Writable marks a tool that changes runtime or GitOps state. The assistant never exposes writable tools
	// to the model and runs them only through deterministic, user-confirmed pending operations.
	Writable bool
	// Terminal marks a tool whose single successful result can finish a request without another model completion.
	Terminal bool
	// TerminalOnError prevents another model completion after this terminal tool fails. The graph returns a
	// deterministic tool-specific failure response instead.
	TerminalOnError bool
	// IncidentInvestigation indicates that executing this tool is evidence
	// of an incident investigation in the current conversation.
	IncidentInvestigation bool
}

// Request describes an input payload for tool execution.
type Request struct {
	ToolName string

	// ToolCallID is the model-provided call ID, empty for deterministic operations.
	ToolCallID string

	// Payload contains decoded tool arguments.
	Payload any
}

// Response describes a tool execution result payload.
type Response struct {
	// Payload contains a JSON-serializable response object.
	Payload any
	// Usage reports auxiliary model or embedding token consumption incurred by the tool.
	Usage conversation.TokenUsage
}

// Tool describes one callable tool implementation.
type Tool interface {
	// Definition returns metadata visible to the model.
	Definition() ToolDefinition
	// Execute runs tool logic for the given request payload.
	Execute(ctx context.Context, request Request) (Response, error)
}
