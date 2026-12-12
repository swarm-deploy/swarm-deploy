package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadAssistantReasoningEffort(t *testing.T) {
	for _, tc := range []struct {
		name    string
		field   string
		want    string
		invalid bool
	}{
		{name: "omitted"},
		{name: "empty", field: `reasoningEffort: ""`},
		{name: "whitespace", field: `reasoningEffort: "   "`},
		{name: "none", field: `reasoningEffort: none`, want: "none"},
		{name: "minimal", field: `reasoningEffort: minimal`, want: "minimal"},
		{name: "low", field: `reasoningEffort: low`, want: "low"},
		{name: "medium", field: `reasoningEffort: medium`, want: "medium"},
		{name: "high", field: `reasoningEffort: high`, want: "high"},
		{name: "xhigh", field: `reasoningEffort: xhigh`, want: "xhigh"},
		{name: "max", field: `reasoningEffort: max`, want: "max"},
		{name: "trimmed", field: `reasoningEffort: " low "`, want: "low"},
		{name: "unknown", field: `reasoningEffort: intense`, invalid: true},
		{name: "wrong case", field: `reasoningEffort: HIGH`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tokenPath := filepath.Join(dir, "token")
			require.NoError(t, os.WriteFile(tokenPath, []byte("test-token"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte("stacks: []\n"), 0o600))
			path := filepath.Join(dir, "swarm-deploy.yaml")
			payload := fmt.Sprintf(`gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml
assistant:
  enabled: true
  model:
    name: chat-model
    openai:
      apiTokenPath: %s
      %s
`, tokenPath, tc.field)
			require.NoError(t, os.WriteFile(path, []byte(payload), 0o600))
			cfg, err := Load(path)
			if tc.invalid {
				require.ErrorContains(t, err, "assistant.model.openai.reasoningEffort")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.Spec.Assistant.Model.OpenAI.ReasoningEffort)
		})
	}
}
