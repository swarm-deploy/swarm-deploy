package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadAssistantEmbeddingMode(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		field string
		want  string
	}{
		{name: "omitted"},
		{name: "empty", field: `embeddingName: ""`},
		{name: "whitespace", field: `embeddingName: "   "`},
		{name: "explicit model", field: `embeddingName: " text-embedding-3-small "`, want: "text-embedding-3-small"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			tokenPath := filepath.Join(dir, "token")
			require.NoError(t, os.WriteFile(tokenPath, []byte("test-token"), 0600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte("stacks: []\n"), 0600))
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
    %s
    openai:
      apiTokenPath: %s
`, testCase.field, tokenPath)
			require.NoError(t, os.WriteFile(path, []byte(payload), 0600))
			cfg, err := Load(path)
			require.NoError(t, err)
			assert.Equal(t, testCase.want, cfg.Spec.Assistant.Model.EmbeddingName)
			assert.Equal(t, "chat-model", cfg.Spec.Assistant.Model.Name)
		})
	}
}
