package assistant

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"go.uber.org/mock/gomock"
)

func TestAnswerRequestResponseGuidance(t *testing.T) {
	tests := []struct {
		name       string
		calls      []conversation.ToolCall
		rounds     int
		wantPrompt bool
	}{
		{name: "initial request"},
		{name: "schemas only", calls: []conversation.ToolCall{{Name: toolLoadName}}},
		{name: "read result", calls: []conversation.ToolCall{{Name: toolLoadName}, {Name: "service_health_get", Result: `{"status":"healthy"}`}}, wantPrompt: true},
		{name: "failed read", calls: []conversation.ToolCall{{Name: "docker_event_list", Error: "journal unavailable"}}, wantPrompt: true},
		{name: "tool budget exhausted", calls: []conversation.ToolCall{{Name: "service_health_get"}}, rounds: maxToolIterations, wantPrompt: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tools := NewMockToolExecutor(gomock.NewController(t))
			tools.EXPECT().Definitions().Return(assistantTestToolDefinitions()).AnyTimes()
			g := &graph{tools: tools}
			messages := make([]llm.Message, 2, 8)
			messages[0] = llm.Message{Role: "system", Content: "original system prompt"}
			messages[1] = llm.Message{Role: "user", Content: "check worker"}
			original := append([]llm.Message(nil), messages...)
			state := &graphExecutionState{
				modelMessages: messages, toolCalls: tt.calls, toolIterations: tt.rounds,
				effectiveToolSet: map[string]struct{}{toolLoadName: {}},
			}
			request, limited := g.answerRequest(state)
			assert.Equal(t, tt.rounds >= maxToolIterations, limited)
			assert.Equal(t, original, state.modelMessages)
			assert.Equal(t, llm.Message{}, messages[:cap(messages)][len(messages)], "request instructions must not mutate stored message capacity")
			assert.Equal(t, original, request.Messages[:len(original)])
			if tt.wantPrompt {
				assert.Equal(t, llm.Message{Role: "system", Content: strings.TrimSpace(responsePrompt)}, request.Messages[len(request.Messages)-1])
			} else {
				assert.Equal(t, original, request.Messages, "discovery must keep its original prompt")
			}
			if limited {
				assert.Empty(t, request.Tools)
				assert.Equal(t, toolLimitFinalAnswer, request.Messages[len(original)].Content)
			} else {
				require.Len(t, request.Tools, 1)
				assert.Equal(t, toolLoadName, request.Tools[0].Name)
			}
			again, _ := g.answerRequest(state)
			assert.Equal(t, request.Messages, again.Messages, "guidance must not accumulate between rounds")
		})
	}
}
