package domain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
)

func TestPreparePersistsReleasesOutsideDigestAndComparisonFields(t *testing.T) {
	file := compose.File{
		Path: "compose.yaml", Digest: "raw-one",
		Compose: compose.Compose{Services: compose.Services{{Name: "api", Image: "example/api:1"}}},
		Releases: map[string]compose.ReleaseDescriptor{"api": {
			Source: "github", ExternalID: "org/api@1", Author: "alice", Body: "first body",
		}},
	}
	first, err := Prepare(file)
	require.NoError(t, err)
	assert.Equal(t, file.Releases, first.Definition.Releases)
	assert.NotContains(t, first.Fields, "releases")
	assert.NotContains(t, first.Fingerprints, "releases")

	file.Digest = "raw-two"
	file.Releases["api"] = compose.ReleaseDescriptor{
		Source: "github", ExternalID: "org/api@1", Author: "bob", Body: "updated body",
	}
	second, err := Prepare(file)
	require.NoError(t, err)
	assert.Equal(t, first.Digest, second.Digest)
	assert.Equal(t, first.ServiceDigests, second.ServiceDigests)
	assert.Empty(t, Compare(first, second))
	assert.Equal(t, "updated body", second.Definition.Releases["api"].Body)
}

func TestPrepareKeepsComposeSourceOutsideStateIdentity(t *testing.T) {
	file := compose.File{
		Path: "/checkout/applications/web.yaml", SourcePath: "applications/web.yaml",
		Compose: compose.Compose{Services: compose.Services{{Name: "api", Image: "example/api:1"}}},
	}
	before, err := Prepare(file)
	require.NoError(t, err)
	file.Path, file.SourcePath = "/checkout/stacks/web/compose.yaml", "stacks/web/compose.yaml"
	after, err := Prepare(file)
	require.NoError(t, err)
	assert.Equal(t, "applications/web.yaml", before.SourceComposePath)
	assert.Equal(t, "stacks/web/compose.yaml", after.SourceComposePath)
	assert.Equal(t, file.Path, after.Definition.Path)
	assert.Equal(t, before.Digest, after.Digest)
	assert.Equal(t, before.ServiceDigests, after.ServiceDigests)
	assert.Empty(t, Compare(before, after))
}

func TestPublicChangeFieldsHideGoModelRepresentation(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		expected string
	}{
		{name: "environment map", path: "environment/Map/MODE", expected: "environment.MODE"},
		{name: "command args", path: "command/Args/0", expected: "command[0]"},
		{name: "inline extra", path: "Extra/entrypoint/Args/0", expected: "entrypoint[0]"},
		{name: "volume wrappers", path: "volumes/Volumes/0/ReadOnly", expected: "volumes[0].read_only"},
		{name: "network wrappers", path: "networks/List/0/IPV4Address", expected: "networks[0].ipv4_address"},
		{name: "label named like parser metadata", path: "labels/Map/AliasMap", expected: "labels.alias_map"},
		{name: "environment named like parser metadata", path: "environment/Map/Keys", expected: "environment.keys"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, publicField(strings.Split(tt.path, "/")))
		})
	}
}

func TestPrepareDoesNotPersistInlineConfigContent(t *testing.T) {
	content := "private-inline-config-value"
	file := compose.File{Compose: compose.Compose{
		Services: compose.Services{{Name: "app", Image: "alpine:3", Configs: []compose.ObjectRef{{Source: "settings"}}}},
		Configs:  compose.Configs{"settings": {Content: &content, Data: []byte(content)}},
	}}
	before, err := Prepare(file)
	require.NoError(t, err)
	config := before.Definition.Compose.Configs["settings"]
	require.NotNil(t, config)
	assert.Nil(t, config.Content)
	assert.Nil(t, config.Data)
	assert.NotEmpty(t, before.Definition.ResourceDigests["configs/settings"])
	assert.True(t, before.Redacted["resources/configs/settings"])
	rendered, err := before.Definition.MarshalYAML()
	require.NoError(t, err)
	assert.NotContains(t, string(rendered), content)

	changed := "different-private-config-value"
	file.Compose.Configs["settings"].Content = &changed
	file.Compose.Configs["settings"].Data = []byte(changed)
	after, err := Prepare(file)
	require.NoError(t, err)
	assert.NotEqual(t, before.Digest, after.Digest)
	changes := Compare(before, after)
	require.Len(t, changes, 1)
	assert.Equal(t, "config", changes[0].ResourceType)
	assert.Equal(t, "settings", changes[0].ResourceName)
	assert.Equal(t, "content", changes[0].Field)
	assert.True(t, changes[0].Redacted)
}

func TestPrepareIgnoresSecuritySourceOnlyChanges(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"policy.json", "renamed.json"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(`{"defaultAction":"SCMP_ACT_ERRNO"}`), 0o600))
	}
	manifest := filepath.Join(dir, "stack.yaml")
	prepare := func(options string) Prepared {
		t.Helper()
		require.NoError(t, os.WriteFile(manifest, []byte("services:\n  app:\n    image: alpine\n    "+options+"\n"), 0o600))
		file, err := compose.NewFileLoader().Load(t.Context(), manifest)
		require.NoError(t, err)
		prepared, err := Prepare(*file)
		require.NoError(t, err)
		return prepared
	}
	for _, tc := range []struct{ name, before, after string }{
		{"empty list", "", "security_opt: []"},
		{"renamed profile", "security_opt: [seccomp=policy.json]", "security_opt: [seccomp=./renamed.json]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := prepare(tc.before), prepare(tc.after)
			assert.Equal(t, before.Digest, after.Digest)
			assert.Equal(t, before.ServiceDigests, after.ServiceDigests)
			if tc.before != "" {
				raw, err := after.Definition.MarshalYAML()
				require.NoError(t, err)
				assert.Contains(t, string(raw), "seccomp=./renamed.json")
			}
		})
	}
}
