//go:generate go run -mod=mod go.uber.org/mock/mockgen -destination=mock_llm.go -package=domain github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain Completer,Embedder

package domain

import "context"

// Completer produces chat completion responses.
type Completer interface {
	// Complete returns the model response, including any usage reported on error.
	Complete(ctx context.Context, request CompletionRequest) (CompletionResponse, error)
}

// Embedder produces vector embeddings for model inputs.
type Embedder interface {
	// Embed returns vectors in input order and any usage reported on error.
	Embed(ctx context.Context, model string, inputs []string) (vectors [][]float64, usage TokenUsage, err error)
}

// CompletionRequest contains the messages and settings for a chat completion.
type CompletionRequest struct {
	// Model identifies the model.
	Model string
	// Temperature controls sampling.
	Temperature float64
	// MaxTokens limits the number of generated tokens.
	MaxTokens int
	// ReasoningEffort requests provider-supported reasoning effort; empty omits the field.
	ReasoningEffort string
	// Messages contains the chat input in conversation order.
	Messages []ModelMessage
	// Tools defines the tools available to the model for this request.
	Tools []ModelTool
	// StructuredOutput requests a strict JSON Schema response when present.
	StructuredOutput *StructuredOutput
}

// CompletionResponse contains the result of a chat completion.
type CompletionResponse struct {
	// Content is the generated text.
	Content string
	// ToolCalls are the calls requested by the model.
	ToolCalls []ModelToolCall
	// Refusal is the model refusal, when present.
	Refusal string
	// FinishReason reports why generation stopped.
	FinishReason string
	// Usage is the token usage reported by the model provider.
	Usage TokenUsage
}

// ModelMessage is a message sent to a chat completion model.
type ModelMessage struct {
	// Role identifies the message author.
	Role string
	// Content is the message text.
	Content string
	// ToolCallID links a tool result to the corresponding assistant tool call.
	ToolCallID string
	// Name is the optional assistant name or the name of a legacy function.
	Name string
	// ToolCalls are the calls requested by an assistant message.
	ToolCalls []ModelToolCall
}

// ModelToolCall is a function call requested by the model.
type ModelToolCall struct {
	// ID correlates the call with its result.
	ID string
	// Name identifies the function to call.
	Name string
	// Arguments contains the raw JSON arguments supplied by the model.
	Arguments string
}

// ModelTool contains only the function data sent to the model.
type ModelTool struct {
	// Name identifies the function to call.
	Name string
	// Description explains the function to the model.
	Description string
	// ParametersJSONSchema describes the function arguments.
	ParametersJSONSchema any
}

// StructuredOutput describes a strict provider-neutral JSON Schema response.
type StructuredOutput struct {
	// Name identifies the response schema.
	Name string
	// Description explains the response schema to the model.
	Description string
	// Schema is the JSON Schema the response must satisfy.
	Schema any
}
