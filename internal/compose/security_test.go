package compose

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSecurityProfileRevision(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "stack.yaml")
	profile := filepath.Join(dir, "policy.json")
	require.NoError(t, os.WriteFile(manifest, []byte(`services:
  app:
    image: alpine
    security_opt: [no-new-privileges:true, apparmor=unconfined, seccomp=./policy.json]
  peer:
    image: alpine
`), 0o600))
	loader := NewFileLoader()
	_, err := loader.Load(t.Context(), manifest)
	require.ErrorIs(t, err, os.ErrNotExist)
	for _, invalid := range []string{"{", "null", "{}", `{"defaultAction":42}`} {
		require.NoError(t, os.WriteFile(profile, []byte(invalid), 0o600))
		_, err = loader.Load(t.Context(), manifest)
		require.ErrorContains(t, err, "defaultAction")
	}
	load := func(action string) (*File, map[string]string, []byte) {
		t.Helper()
		require.NoError(t, os.WriteFile(profile, []byte(`{"defaultAction":"`+action+`"}`), 0o600))
		file, loadErr := loader.Load(t.Context(), manifest)
		require.NoError(t, loadErr)
		digests, digestErr := ServiceDigests(file)
		require.NoError(t, digestErr)
		canonical, canonicalErr := Canonicalize(file.Compose)
		require.NoError(t, canonicalErr)
		assert.NotContains(t, string(canonical), action)
		return file, digests, canonical
	}
	before, first, oldState := load("SCMP_ACT_ERRNO")
	after, second, newState := load("SCMP_ACT_KILL")
	assert.NotEqual(t, before.Digest, after.Digest)
	assert.NotEqual(t, oldState, newState)
	assert.NotEqual(t, first["app"], second["app"])
	assert.Equal(t, first["peer"], second["peer"])
	raw, err := after.MarshalYAML()
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "SCMP_ACT_KILL")
	assert.Contains(t, string(raw), "seccomp=./policy.json")
}

func TestRejectInvalidSecurityOptions(t *testing.T) {
	for _, entry := range []string{"null", "no-new-privileges, ~", "label=disable", "apparmor=custom", "no-new-privileges=false",
		"no-new-privileges, no-new-privileges:true", "apparmor=unconfined, apparmor=unconfined",
		"seccomp=a, seccomp=b", "seccomp=unconfined", "seccomp=/etc/policy", "seccomp=../policy", "seccomp="} {
		t.Run(entry, func(t *testing.T) {
			_, err := Parse([]byte("services: {app: {image: alpine, security_opt: [" + entry + "]}}"))
			require.ErrorContains(t, err, "security_opt")
		})
	}
}
