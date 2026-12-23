package compose_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
)

const releaseCompose = `services:
  api:
    image: example/api:1
    x-swarm-deploy-release:
      source: github
      external_id: org/api@1
      revision: abc1234
      author: alice
      body: |-
        ## API
        {{ .NotATemplate }}
  worker:
    image: example/worker:1
    x-ignored: {owner: platform}
    x-swarm-deploy-release:
      source: github
      external_id: org/worker@2
      author: bob
      body: Worker changes
`

func TestFileLoaderExtractsServiceScopedReleasesAndRoundTrips(t *testing.T) {
	file := loadReleaseCompose(t, releaseCompose)
	require.Len(t, file.Releases, 2)
	assert.Equal(t, "org/api@1", file.Releases["api"].ExternalID)
	assert.Equal(t, "abc1234", file.Releases["api"].Revision)
	assert.Empty(t, file.Releases["worker"].Revision)
	assert.Equal(t, "org/worker@2", file.Releases["worker"].ExternalID)
	assert.Contains(t, file.Releases["api"].Body, "{{ .NotATemplate }}")

	encoded, err := file.MarshalYAML()
	require.NoError(t, err)
	assert.Contains(t, string(encoded), compose.ReleaseExtension)
	roundTrip := loadReleaseCompose(t, string(encoded))
	assert.Equal(t, file.Releases, roundTrip.Releases)
}

func TestFileLoaderExtractsReleasesForNumericAndStringServiceNames(t *testing.T) {
	file := loadReleaseCompose(t, `x-release: &release
  source: github
  external_id: org/api@1
  author: alice
  body: Base changes
x-service: &service
  image: example/api:1
  x-swarm-deploy-release:
    <<: *release
    body: Numeric service changes
services:
  123:
    <<: *service
  api:
    image: example/api:1
    x-swarm-deploy-release: *release
`)

	require.Len(t, file.Releases, 2)
	assert.Equal(t, "org/api@1", file.Releases["123"].ExternalID)
	assert.Equal(t, "Numeric service changes", file.Releases["123"].Body)
	assert.Equal(t, "org/api@1", file.Releases["api"].ExternalID)
	assert.Equal(t, "Base changes", file.Releases["api"].Body)
}

func TestFileLoaderValidatesReleaseForNumericServiceName(t *testing.T) {
	_, err := compose.NewFileLoaderWithReader(func(context.Context, string) ([]byte, error) {
		return []byte(`services:
  123:
    image: example/api:1
    x-swarm-deploy-release:
      source: github
      external_id: 42
      author: alice
      body: Numeric service changes
  api:
    image: example/api:1
    x-swarm-deploy-release:
      source: github
      external_id: org/api@1
      author: alice
      body: API changes
`), nil
	}).Load(t.Context(), "compose.yaml")

	require.Error(t, err)
	assert.ErrorContains(t, err, `service "123"`)
	assert.ErrorContains(t, err, "x-swarm-deploy-release.external_id")
	assert.ErrorContains(t, err, "must be a string")
}

func TestFileLoaderExtractsReleasesThroughServicesAliasesAndRootMerges(t *testing.T) {
	const sharedServices = `x-services: &services
  123:
    image: example/api:1
    x-swarm-deploy-release:
      source: github
      external_id: org/api@1
      author: alice
      body: API changes
x-root: &root
  services: *services
`
	tests := []struct {
		name, suffix string
		wantRelease  bool
	}{
		{name: "services alias", suffix: "services: *services\n", wantRelease: true},
		{name: "root merge", suffix: "<<: *root\n", wantRelease: true},
		{name: "root merge sequence", suffix: "<<: [*root, {services: {}}]\n", wantRelease: true},
		{name: "explicit services override merge", suffix: "<<: *root\nservices: {123: {image: example/api:2}}\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file := loadReleaseCompose(t, sharedServices+test.suffix)
			require.Len(t, file.Compose.Services, 1)
			if test.wantRelease {
				require.Len(t, file.Releases, 1)
				assert.Equal(t, "API changes", file.Releases["123"].Body)
			} else {
				assert.Empty(t, file.Releases)
			}
			encoded, err := file.MarshalYAML()
			require.NoError(t, err)
			assert.Equal(t, file.Releases, loadReleaseCompose(t, string(encoded)).Releases)
		})
	}
}

func TestFileLoaderValidatesReleasesThroughServicesAliasesAndRootMerges(t *testing.T) {
	for _, suffix := range []string{"services: *services\n", "<<: {services: *services}\n"} {
		t.Run(suffix, func(t *testing.T) {
			_, err := compose.NewFileLoaderWithReader(func(context.Context, string) ([]byte, error) {
				return []byte("x-services: &services\n  api:\n    image: example/api:1\n" +
					"    x-swarm-deploy-release: {source: github}\n" + suffix), nil
			}).Load(t.Context(), "compose.yaml")
			require.ErrorContains(t, err, "x-swarm-deploy-release.external_id")
		})
	}
}

func TestFileLoaderValidatesReleaseExtension(t *testing.T) {
	tests := []struct {
		name       string
		extension  string
		diagnostic string
	}{
		{name: "mapping", extension: "x-swarm-deploy-release: invalid", diagnostic: "must be a mapping"},
		{name: "required", extension: "x-swarm-deploy-release: {source: github}", diagnostic: "external_id"},
		{name: "type", extension: "x-swarm-deploy-release: {source: github, external_id: 42, author: a, body: b}", diagnostic: "must be a string"},
		{name: "numeric revision", extension: "x-swarm-deploy-release: {source: github, external_id: id, author: a, body: b, revision: 42}", diagnostic: "must be a string"},
		{name: "unknown", extension: "x-swarm-deploy-release: {source: github, external_id: id, author: a, body: b, extra: x}", diagnostic: "unsupported release field"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := compose.NewFileLoaderWithReader(func(context.Context, string) ([]byte, error) {
				return []byte("services:\n  api:\n    image: example/api:1\n    " + test.extension + "\n"), nil
			}).Load(t.Context(), "compose.yaml")
			require.ErrorContains(t, err, test.diagnostic)
			assert.ErrorContains(t, err, "x-swarm-deploy-release")
		})
	}
}

func TestFileLoaderValidatesReleaseBodyByteLimit(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantError bool
	}{
		{
			name: "ASCII beyond previous rune limit",
			body: strings.Repeat("a", 64*1024+1),
		},
		{
			name: "exact byte limit",
			body: strings.Repeat("a", compose.MaxReleaseBodyBytes),
		},
		{
			name:      "one byte over limit",
			body:      strings.Repeat("a", compose.MaxReleaseBodyBytes+1),
			wantError: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file, err := compose.NewFileLoaderWithReader(func(context.Context, string) ([]byte, error) {
				return []byte("services:\n  api:\n    image: example/api:1\n    x-swarm-deploy-release:\n" +
					"      source: github\n      external_id: org/api@1\n      author: alice\n      body: " +
					test.body + "\n"), nil
			}).Load(t.Context(), "compose.yaml")
			if test.wantError {
				require.ErrorContains(t, err, "must not exceed 262144 bytes")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.body, file.Releases["api"].Body)
		})
	}
}

func TestReleaseMetadataDoesNotChangeEffectiveDigests(t *testing.T) {
	first := loadReleaseCompose(t, releaseCompose)
	second := loadReleaseCompose(t, strings.Replace(releaseCompose, "Worker changes", "Новый текст", 1))
	assert.NotEqual(t, first.Digest, second.Digest, "raw Compose digest includes the extension")

	firstCanonical, err := compose.Canonicalize(first.Compose)
	require.NoError(t, err)
	secondCanonical, err := compose.Canonicalize(second.Compose)
	require.NoError(t, err)
	assert.Equal(t, firstCanonical, secondCanonical)
	assert.NotContains(t, string(firstCanonical), "org/api@1")
	firstServices, err := compose.ServiceDigests(first)
	require.NoError(t, err)
	secondServices, err := compose.ServiceDigests(second)
	require.NoError(t, err)
	assert.Equal(t, firstServices, secondServices)

	revised := loadReleaseCompose(t, strings.Replace(releaseCompose, "abc1234", "def5678", 1))
	revisedCanonical, err := compose.Canonicalize(revised.Compose)
	require.NoError(t, err)
	assert.Equal(t, firstCanonical, revisedCanonical)
	revisedServices, err := compose.ServiceDigests(revised)
	require.NoError(t, err)
	assert.Equal(t, firstServices, revisedServices)

	imageChanged := loadReleaseCompose(t, strings.Replace(releaseCompose, "example/api:1", "example/api:2", 1))
	imageDigests, err := compose.ServiceDigests(imageChanged)
	require.NoError(t, err)
	assert.NotEqual(t, firstServices["api"], imageDigests["api"])
	assert.Equal(t, firstServices["worker"], imageDigests["worker"])
}

func loadReleaseCompose(t *testing.T, source string) *compose.File {
	t.Helper()
	file, err := compose.NewFileLoaderWithReader(func(context.Context, string) ([]byte, error) {
		return []byte(source), nil
	}).Load(t.Context(), "compose.yaml")
	require.NoError(t, err)
	return file
}
