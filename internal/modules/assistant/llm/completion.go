//go:generate go run -mod=mod go.uber.org/mock/mockgen -destination=mocks.go -package=llm github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm Completer,Embedder

package llm

import "context"

// Completer produces chat completion responses.
type Completer interface {
	// Complete returns the model response, including any usage reported on error.
	Complete(ctx context.Context, request CompletionRequest) (CompletionResponse, error)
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
	Messages []Message
	// Tools defines the tools available to the model for this request.
	Tools []Tool
	// StructuredOutput requests a strict JSON Schema response when present.
	StructuredOutput *StructuredOutput
}

// CompletionResponse contains the result of a chat completion.
type CompletionResponse struct {
	// Content is the generated text.
	Content string
	// ToolCalls are the calls requested by the model.
	ToolCalls []ToolCall
	// Refusal is the model refusal, when present.
	Refusal string
	// FinishReason reports why generation stopped.
	FinishReason string
	// Usage is the token usage reported by the model provider.
	Usage Usage
}

// Message is a message sent to a chat completion model.
type Message struct {
	// Role identifies the message author.
	Role string
	// Content is the message text.
	Content string
	// ToolCallID links a tool result to the corresponding assistant tool call.
	ToolCallID string
	// Name is the optional assistant name or the name of a legacy function.
	Name string
	// ToolCalls are the calls requested by an assistant message.
	ToolCalls []ToolCall
}

// ToolCall is a function call requested by the model.
type ToolCall struct {
	// ID correlates the call with its result.
	ID string
	// Name identifies the function to call.
	Name string
	// Arguments contains the raw JSON arguments supplied by the model.
	Arguments string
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
