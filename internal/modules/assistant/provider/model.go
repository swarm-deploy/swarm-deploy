//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=$GOFILE -destination=mock_completer.go -package=provider

package provider

import (
	"context"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

const roleAssistant = "assistant"

// Completer produces chat completion responses.
type Completer interface {
	// Complete returns the provider response, including any usage reported on error.
	Complete(ctx context.Context, req Request) (Response, error)
}

// Message is a message sent to the chat completion provider.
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

// ToolCall is a function call requested by the chat completion provider.
type ToolCall struct {
	// ID correlates the call with its result.
	ID string
	// Name identifies the function to call.
	Name string
	// Arguments contains the raw JSON arguments supplied by the provider.
	Arguments string
}

// JSONSchemaOutput describes a strict provider-independent JSON Schema response.
type JSONSchemaOutput struct {
	// Name identifies the response schema.
	Name string
	// Description explains the response schema to the model.
	Description string
	// Schema is the JSON Schema the response must satisfy.
	Schema map[string]any
}

// Request contains the messages and settings for a chat completion.
type Request struct {
	// Model identifies the provider model.
	Model string
	// Temperature controls sampling.
	Temperature float64
	// MaxTokens limits the number of generated tokens.
	MaxTokens int
	// Messages contains the chat input in conversation order.
	Messages []Message
	// Tools defines the tools available to the provider for this request.
	Tools []routing.ToolDefinition
	// JSONSchemaOutput requests a strict JSON Schema response when present.
	JSONSchemaOutput *JSONSchemaOutput
}

// Response contains the result of a chat completion.
type Response struct {
	// Content is the generated text.
	Content string
	// ToolCalls are the calls requested by the provider.
	ToolCalls []ToolCall
	// Refusal is the model refusal, when present.
	Refusal string
	// FinishReason reports why generation stopped.
	FinishReason string
	// Usage is the token usage reported by the provider.
	Usage conversation.TokenUsage
}

// MessageFromTurn converts a persisted conversation turn into provider input.
func MessageFromTurn(turn conversation.Turn) Message {
	message := Message{Role: turn.Role, Content: turn.Content}
	if turn.Role != roleAssistant || len(turn.Artifacts) == 0 {
		return message
	}

	var content strings.Builder
	content.WriteString(turn.Content)
	content.WriteString("\n\nArtifacts:")
	for _, artifact := range turn.Artifacts {
		content.WriteString("\n- ")
		content.WriteString(artifact.Label)
		if artifact.URL != "" {
			content.WriteString(": ")
			content.WriteString(artifact.URL)
		}
	}
	message.Content = content.String()
	return message
}
