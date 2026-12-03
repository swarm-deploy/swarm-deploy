package modelcontext

import (
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
)

// ConversationUsage converts provider-neutral usage into persisted conversation usage.
func ConversationUsage(usage llm.Usage) conversation.TokenUsage {
	return conversation.TokenUsage{
		InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens, TotalTokens: usage.TotalTokens,
	}
}
