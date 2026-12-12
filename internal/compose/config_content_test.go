package compose

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileLoaderInlineConfig(t *testing.T) {
	t.Setenv("INLINE_CONFIG_VAR", "controller-value")
	tests := []struct {
		name string
		yaml string
		data string
	}{
		{name: "single line", yaml: `"hello"`, data: "hello"},
		{name: "multiline literal", yaml: "|\n      first\n      ${INLINE_CONFIG_VAR}\n", data: "first\n${INLINE_CONFIG_VAR}\n"},
		{name: "empty", yaml: `""`, data: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loader := inlineConfigLoader(t, "configs:\n  settings:\n    content: "+tt.yaml)
			file, err := loader.Load(context.Background(), "compose.yaml")
			require.NoError(t, err)
			config := file.Compose.Configs["settings"]
			require.NotNil(t, config.Content)
			assert.Equal(t, tt.data, *config.Content)
			assert.Equal(t, []byte(tt.data), config.Data)
			assert.Empty(t, config.File)
			sum := sha256.Sum256([]byte(tt.data))
			assert.Equal(t, hex.EncodeToString(sum[:]), file.ResourceDigests["configs/settings"])
		})
	}
}

func TestFileLoaderRejectsConflictingInlineConfigSources(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		err  string
	}{
		{name: "file", yaml: `{file: missing.txt, content: "text"}`, err: "cannot be combined with file"},
		{name: "external", yaml: `{external: true, content: "text"}`, err: "cannot be used with external: true"},
		{name: "empty inline and file", yaml: `{file: missing.txt, content: ""}`, err: "cannot be combined with file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loader := inlineConfigLoader(t, "configs: {settings: "+tt.yaml+"}")
			_, err := loader.Load(context.Background(), "compose.yaml")
			var validationErr *ValidateComposeError
			require.ErrorAs(t, err, &validationErr)
			require.ErrorContains(t, err, tt.err)
		})
	}
}

func TestInlineConfigChangesOnlyDependentServiceDigest(t *testing.T) {
	load := func(content string) *File {
		t.Helper()
		loader := inlineConfigLoader(t, fmt.Sprintf(`
services:
  app:
    image: alpine:3
    configs: [settings]
  other:
    image: alpine:3
configs:
  settings:
    content: %q
`, content))
		file, err := loader.Load(context.Background(), "compose.yaml")
		require.NoError(t, err)
		return file
	}
	before, after := load("before"), load("after")
	assert.NotEqual(t, before.Digest, after.Digest)
	beforeDigests, err := ServiceDigests(before)
	require.NoError(t, err)
	afterDigests, err := ServiceDigests(after)
	require.NoError(t, err)
	assert.NotEqual(t, beforeDigests["app"], afterDigests["app"])
	assert.Equal(t, beforeDigests["other"], afterDigests["other"])
	assert.Empty(t, after.Compose.Services[0].Configs[0].File)
}

func inlineConfigLoader(t *testing.T, source string) FileLoader {
	t.Helper()
	return NewFileLoaderWithReader(func(_ context.Context, path string) ([]byte, error) {
		if path != "compose.yaml" {
			t.Errorf("unexpected file read: %s", path)
			return nil, os.ErrNotExist
		}
		return []byte(source), nil
	})
}
