package modelcontext

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
)

func TestMessageFromTurn(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		turn     conversation.Turn
		expected string
	}{
		{name: "user", turn: conversation.Turn{Role: "user", Content: "hello"}, expected: "hello"},
		{
			name: "assistant artifacts",
			turn: conversation.Turn{Role: "assistant", Content: "created", Artifacts: []conversation.Artifact{
				{Label: "PR #42", URL: "https://example.test/pull/42"}, {Label: "branch"},
			}},
			expected: "created\n\nArtifacts:\n- PR #42: https://example.test/pull/42\n- branch",
		},
		{
			name:     "non-assistant artifacts are not formatted",
			turn:     conversation.Turn{Role: "tool", Content: "result", Artifacts: []conversation.Artifact{{Label: "ignored"}}},
			expected: "result",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			message := MessageFromTurn(testCase.turn)
			assert.Equal(t, testCase.turn.Role, message.Role)
			assert.Equal(t, testCase.expected, message.Content)
		})
	}
}
