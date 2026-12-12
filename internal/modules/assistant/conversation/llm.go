package conversation

import (
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
)

const roleAssistant = "assistant"

// MessageForModel converts a persisted conversation turn into model input.
func MessageForModel(turn Turn) llm.Message {
	message := llm.Message{Role: turn.Role, Content: turn.Content}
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

// TokenUsageFromLLM converts provider-neutral usage into persisted conversation usage.
func TokenUsageFromLLM(usage llm.Usage) TokenUsage {
	return TokenUsage{
		InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens, TotalTokens: usage.TotalTokens,
	}
}
