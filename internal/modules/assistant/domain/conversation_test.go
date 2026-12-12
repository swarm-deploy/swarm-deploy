package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMessageForModel(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		turn     Turn
		expected string
	}{
		{name: "user", turn: Turn{Role: "user", Content: "hello"}, expected: "hello"},
		{
			name: "assistant artifacts",
			turn: Turn{Role: "assistant", Content: "created", Artifacts: []Artifact{
				{Label: "PR #42", URL: "https://example.test/pull/42"}, {Label: "branch"},
			}},
			expected: "created\n\nArtifacts:\n- PR #42: https://example.test/pull/42\n- branch",
		},
		{
			name:     "non-assistant artifacts are not formatted",
			turn:     Turn{Role: "tool", Content: "result", Artifacts: []Artifact{{Label: "ignored"}}},
			expected: "result",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			message := MessageForModel(testCase.turn)
			assert.Equal(t, testCase.turn.Role, message.Role)
			assert.Equal(t, testCase.expected, message.Content)
		})
	}
}
