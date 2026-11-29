package model

import (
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
