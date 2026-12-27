package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadWithStacksFile(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
    extra: ignored
    sync:
      policy:
        selfHeal: false
  - name: worker
    composeFile: worker/docker-compose.yml
`)
	if err := os.WriteFile(stacksPath, stacksPayload, 0o600); err != nil {
		require.NoError(t, err, "write stacks file")
	}

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
  stacks:
    file: ./stacks.yaml
`)
	if err := os.WriteFile(configPath, configPayload, 0o600); err != nil {
		require.NoError(t, err, "write config file")
	}

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	stacks := cfg.Stacks()
	require.Len(t, stacks, 2, "expected 2 stacks")
	assert.Equal(t, "app", stacks[0].Name, "unexpected first stack")
	require.NotNil(t, stacks[0].Sync.Policy.SelfHeal, "expected stack self-heal override")
	assert.False(t, *stacks[0].Sync.Policy.SelfHeal, "unexpected stack self-heal override")
	assert.Equal(t, "worker", stacks[1].Name, "unexpected second stack")
}

func TestLoadAgeIdentityIndependentlyOfRotation(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			dir := t.TempDir()
			identityPath := filepath.Join(dir, "identity")
			require.NoError(t, os.WriteFile(identityPath, []byte("private-identity-marker"), 0o600))
			path := filepath.Join(dir, "swarm-deploy.yaml")
			require.NoError(t, os.WriteFile(path, fmt.Appendf(nil, `gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
  stacks:
    file: ./stacks.yaml
  resourceRotation:
    enabled: %t
  secrets:
    age:
      identityFile: %s
`, enabled, identityPath), 0o600))
			cfg, err := Load(path)
			require.NoError(t, err)
			assert.Equal(t, enabled, cfg.Spec.GitOps.ResourceRotation.Enabled)
			assert.Equal(t, identityPath, cfg.Spec.GitOps.Secrets.Age.IdentityFile.Path)
			assert.Equal(t, []byte("private-identity-marker"), cfg.Spec.GitOps.Secrets.Age.IdentityFile.Content)
		})
	}
}

func TestLoadAppliesDefaultSyncInterval(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
  stacks:
    file: ./stacks.yaml
`)
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	assert.Equal(t, time.Minute, cfg.Spec.GitOps.Sync.Interval.Value, "expected default sync interval")
}

func TestLoadUsesSyncIntervalFromConfig(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
    interval: 15s
  stacks:
    file: ./stacks.yaml
`)
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	assert.Equal(t, 15*time.Second, cfg.Spec.GitOps.Sync.Interval.Value, "expected configured sync interval")
}

func TestLoadGitPullTimeout(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		expected time.Duration
	}{
		{name: "default", expected: 2 * time.Minute},
		{name: "configured", value: "      timeout: 45s\n", expected: 45 * time.Second},
		{name: "zero uses default", value: "      timeout: 0s\n", expected: 2 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte("stacks: []\n"), 0o600))
			path := filepath.Join(dir, "swarm-deploy.yaml")
			data := "gitops:\n  git:\n    repository: https://example.com/repo.git\n" +
				"    pull:\n" + tt.value + "  stacks:\n    file: ./stacks.yaml\n"
			require.NoError(t, os.WriteFile(path, []byte(data), 0o600))
			cfg, err := Load(path)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, cfg.Spec.GitOps.Git.Pull.Timeout.Value)
		})
	}
}

func TestLoadSyncParallelism(t *testing.T) {
	tests := []struct {
		name     string
		sync     string
		expected int
	}{
		{name: "default", sync: "    mode: pull\n", expected: 1},
		{name: "configured", sync: "    mode: pull\n    parallelism: 2\n", expected: 2},
		{name: "zero uses default", sync: "    mode: pull\n    parallelism: 0\n", expected: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte("stacks: []\n"), 0o600))
			configPath := filepath.Join(dir, "swarm-deploy.yaml")
			configPayload := "gitops:\n  git:\n    repository: https://example.com/repo.git\n  sync:\n" + tt.sync +
				"  stacks:\n    file: ./stacks.yaml\n"
			require.NoError(t, os.WriteFile(configPath, []byte(configPayload), 0o600))

			cfg, err := Load(configPath)

			require.NoError(t, err)
			assert.Equal(t, tt.expected, cfg.Spec.GitOps.Sync.Parallelism)
		})
	}
}

func TestLoadImagePolicy(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte("stacks: []\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "swarm-deploy.yaml"), []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
    policy:
      selfHeal: true
      image:
        tag:
          required: true
          no_latest: true
          only_sha: true
  stacks:
    file: ./stacks.yaml
`), 0o600))

	cfg, err := Load(filepath.Join(dir, "swarm-deploy.yaml"))
	require.NoError(t, err)
	assert.True(t, cfg.Spec.GitOps.Sync.Policy.SelfHeal)
	assert.True(t, cfg.Spec.GitOps.Sync.Policy.Image.Enabled())
	assert.Equal(t, ImageTagPolicySpec{Required: true, NoLatest: true, OnlySHA: true},
		cfg.Spec.GitOps.Sync.Policy.Image.Tag)
}

func TestLoadAppliesSecretRotationCleanupDefaults(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte(`
stacks:
  - name: app
    composeFile: app.yaml
`), 0o600), "write stacks file")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "swarm-deploy.yaml"), []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
  stacks:
    file: ./stacks.yaml
  resourceRotation:
    enabled: true
    cleanup:
      enabled: true
`), 0o600), "write config file")

	cfg, err := Load(filepath.Join(dir, "swarm-deploy.yaml"))
	require.NoError(t, err, "load config")
	assert.Equal(t, 4*time.Hour, cfg.Spec.GitOps.ResourceRotation.Cleanup.Interval.Value, "unexpected cleanup interval default")
	assert.Equal(t, 2, cfg.Spec.GitOps.ResourceRotation.Cleanup.KeepLast, "unexpected cleanup keepLast default")
	assert.Equal(t, time.Hour, cfg.Spec.GitOps.ResourceRotation.Cleanup.MinAge.Value, "unexpected cleanup minAge default")
}

func TestLoadValidatesSecretRotationCleanup(t *testing.T) {
	tests := []struct {
		name     string
		rotation string
		errText  string
	}{
		{
			name: "requires rotation",
			rotation: `cleanup:
      enabled: true`,
			errText: "gitops.resourceRotation.cleanup.enabled requires gitops.resourceRotation.enabled=true",
		},
		{
			name: "rejects negative interval",
			rotation: `enabled: true
    cleanup:
      enabled: true
      interval: -1s`,
			errText: "gitops.resourceRotation.cleanup.interval must be > 0",
		},
		{
			name: "rejects negative keepLast",
			rotation: `enabled: true
    cleanup:
      enabled: true
      keepLast: -1`,
			errText: "gitops.resourceRotation.cleanup.keepLast must be >= 1",
		},
		{
			name: "rejects negative minAge",
			rotation: `enabled: true
    cleanup:
      enabled: true
      minAge: -1s`,
			errText: "gitops.resourceRotation.cleanup.minAge must be > 0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte(`
stacks:
  - name: app
    composeFile: app.yaml
`), 0o600), "write stacks file")
			payload := fmt.Sprintf(`
gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
  stacks:
    file: ./stacks.yaml
  resourceRotation:
    %s
`, tt.rotation)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "swarm-deploy.yaml"), []byte(payload), 0o600), "write config file")

			_, err := Load(filepath.Join(dir, "swarm-deploy.yaml"))
			require.Error(t, err, "expected validation error")
			assert.Contains(t, err.Error(), tt.errText, "unexpected validation error")
		})
	}
}

func TestLoadFailsWithoutStacksFile(t *testing.T) {
	dir := t.TempDir()

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
`)
	if err := os.WriteFile(configPath, configPayload, 0o600); err != nil {
		require.NoError(t, err, "write config file")
	}

	_, err := Load(configPath)
	require.Error(t, err, "expected error")
	assert.Contains(t, err.Error(), "gitops.stacks.file is required", "unexpected error")
}

func TestLoadAllowsMissingStacksFileBeforeFirstSync(t *testing.T) {
	dir := t.TempDir()

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
  stacks:
    file: ./stacks.yaml
`)
	if err := os.WriteFile(configPath, configPayload, 0o600); err != nil {
		require.NoError(t, err, "write config file")
	}

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	assert.Empty(t, cfg.Stacks(), "stacks must be loaded later from git repository during sync")
}

func TestLoadWithNetworksFile(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	networksPath := filepath.Join(dir, "networks.yaml")
	networksPayload := []byte(`
networks:
  - name: app_backend
    labels:
      team: platform
`)
	require.NoError(t, os.WriteFile(networksPath, networksPayload, 0o600), "write networks file")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
  stacks:
    file: ./stacks.yaml
  networks:
    file: ./networks.yaml
`)
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	networks := cfg.Networks()
	require.Len(t, networks, 1, "expected one network")
	assert.Equal(t, "app_backend", networks[0].Name, "unexpected network name")
	assert.Equal(t, "overlay", networks[0].Driver, "unexpected default network driver")
}

func TestLoadAllowsMissingNetworksFileBeforeFirstSync(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
  stacks:
    file: ./stacks.yaml
  networks:
    file: ./networks.yaml
`)
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	assert.Empty(t, cfg.Networks(), "networks must be loaded later from git repository during sync")
}

func TestLoadWebAddressUsedForSingleServer(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	if err := os.WriteFile(stacksPath, stacksPayload, 0o600); err != nil {
		require.NoError(t, err, "write stacks file")
	}

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml

web:
  address: ":18080"
  basePath: /infrastructure/swarm/
  pwa:
    name: "My Cluster"
    shortName: "mc"
  ui:
    logViewer:
      linkFields:
        trace-id: "http://tracer.example/{value}"
`)
	if err := os.WriteFile(configPath, configPayload, 0o600); err != nil {
		require.NoError(t, err, "write config file")
	}

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	assert.Equal(t, ":18080", cfg.Spec.Web.Address, "expected web.address")
	assert.Equal(t, "/infrastructure/swarm", cfg.Spec.Web.BasePath, "expected normalized web.basePath")
	assert.Equal(t, "My Cluster", cfg.Spec.Web.PWA.Name, "expected web.pwa.name")
	assert.Equal(t, "mc", cfg.Spec.Web.PWA.ShortName, "expected web.pwa.shortName")
	assert.Equal(t, map[string]string{"trace-id": "http://tracer.example/{value}"}, cfg.Spec.Web.UI.LogViewer.LinkFields)
	assert.Equal(t, defaultWebhookAddress, cfg.Spec.GitOps.Sync.Webhook.Address, "expected gitops.sync.webhook.address")
}

func TestLoadOptionalClusterJournalEndpoint(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte("stacks: []\n"), 0o600))
	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	require.NoError(t, os.WriteFile(configPath, []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml
cluster:
  journal:
    endpoint: "  node-journal:9090  "
`), 0o600))

	cfg, err := Load(configPath)
	require.NoError(t, err)
	assert.Equal(t, "node-journal:9090", cfg.Spec.Cluster.Journal.Endpoint)
}

func TestLoadWebAddressDefaults(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	if err := os.WriteFile(stacksPath, stacksPayload, 0o600); err != nil {
		require.NoError(t, err, "write stacks file")
	}

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml
`)
	if err := os.WriteFile(configPath, configPayload, 0o600); err != nil {
		require.NoError(t, err, "write config file")
	}

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	assert.Equal(t, defaultWebAddress, cfg.Spec.Web.Address, "expected web.address")
	assert.Empty(t, cfg.Spec.Web.Origin, "expected web.origin")
	assert.Equal(t, defaultWebBasePath, cfg.Spec.Web.BasePath, "expected web.basePath")
	assert.Equal(t, defaultPWAName, cfg.Spec.Web.PWA.Name, "expected web.pwa.name")
	assert.Equal(t, defaultPWAName, cfg.Spec.Web.PWA.ShortName, "expected web.pwa.shortName")
	assert.Equal(t, defaultWebhookAddress, cfg.Spec.GitOps.Sync.Webhook.Address, "expected gitops.sync.webhook.address")
}

func TestValidateWebBasePath(t *testing.T) {
	testCases := []struct {
		name     string
		basePath string
		wantErr  string
	}{
		{name: "root", basePath: "/"},
		{name: "nested", basePath: "/infrastructure/swarm"},
		{name: "unreserved characters", basePath: "/Swarm-Deploy_v1.2~/metrics"},
		{name: "wildcard braces", basePath: "/swarm/{stack}", wantErr: "invalid character"},
		{name: "unclosed wildcard", basePath: "/swarm/{stack", wantErr: "invalid character"},
		{name: "encoded slash", basePath: "/swarm%2Fdeploy", wantErr: "percent-encoded"},
		{name: "encoded dot segments", basePath: "/swarm/%2e%2e/admin", wantErr: "percent-encoded"},
		{name: "encoded wildcard", basePath: "/swarm/%7Bstack%7D", wantErr: "percent-encoded"},
		{name: "double encoded segment", basePath: "/swarm/%252f", wantErr: "percent-encoded"},
		{name: "invalid escape", basePath: "/swarm/%GG", wantErr: "percent-encoded"},
		{name: "space", basePath: "/swarm deploy", wantErr: "invalid character"},
		{name: "control character", basePath: "/swarm\nadmin", wantErr: "invalid character"},
		{name: "colon", basePath: "/swarm:admin", wantErr: "invalid character"},
		{name: "relative", basePath: "infrastructure/swarm", wantErr: "must start with /"},
		{name: "query", basePath: "/swarm?mode=all", wantErr: "without query"},
		{name: "fragment", basePath: "/swarm#status", wantErr: "without query"},
		{name: "backslash", basePath: `/swarm\\admin`, wantErr: "without query"},
		{name: "empty segment", basePath: "/infrastructure//swarm", wantErr: "empty path segments"},
		{name: "current segment", basePath: "/infrastructure/./swarm", wantErr: ". or .."},
		{name: "parent segment", basePath: "/infrastructure/../swarm", wantErr: ". or .."},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := &Config{Spec: Spec{Web: WebSpec{BasePath: testCase.basePath}}}
			err := errors.Join(cfg.validateWeb()...)
			if testCase.wantErr == "" {
				require.NoError(t, err, "validate web base path")
				return
			}

			require.Error(t, err, "expected validation error")
			assert.Contains(t, err.Error(), testCase.wantErr, "unexpected validation error")
		})
	}
}

func TestValidateWebOrigin(t *testing.T) {
	testCases := []struct {
		name, origin, wantErr string
	}{
		{name: "absent"},
		{name: "https", origin: "https://swarm.example"},
		{name: "http with port", origin: "http://swarm.example:8080"},
		{name: "missing scheme", origin: "swarm.example", wantErr: "absolute HTTP or HTTPS origin"},
		{name: "missing host", origin: "https://", wantErr: "absolute HTTP or HTTPS origin"},
		{name: "unsupported scheme", origin: "ftp://swarm.example", wantErr: "must use http or https"},
		{name: "user info", origin: "https://user@swarm.example", wantErr: "must not contain"},
		{name: "path", origin: "https://swarm.example/swarm", wantErr: "must not contain"},
		{name: "query", origin: "https://swarm.example?cluster=prod", wantErr: "must not contain"},
		{name: "fragment", origin: "https://swarm.example#status", wantErr: "must not contain"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			err := errors.Join((&Config{Spec: Spec{Web: WebSpec{Origin: testCase.origin, BasePath: "/"}}}).validateWeb()...)
			if testCase.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, testCase.wantErr)
		})
	}
}

func TestNormalizeWebOrigin(t *testing.T) {
	for _, testCase := range []struct{ input, want string }{
		{input: "", want: ""},
		{input: " https://swarm.example/ ", want: "https://swarm.example"},
		{input: "https://swarm.example", want: "https://swarm.example"},
		{input: "https://swarm.example//", want: "https://swarm.example//"},
	} {
		t.Run(fmt.Sprintf("%q", testCase.input), func(t *testing.T) {
			assert.Equal(t, testCase.want, normalizeWebOrigin(testCase.input))
		})
	}
}

func TestNormalizeWebBasePath(t *testing.T) {
	testCases := []struct {
		input string
		want  string
	}{
		{input: "", want: "/"},
		{input: "/", want: "/"},
		{input: "/swarm/", want: "/swarm"},
		{input: "/infrastructure/swarm/", want: "/infrastructure/swarm"},
		{input: "/swarm//", want: "/swarm//"},
		{input: "//", want: "//"},
	}

	for _, testCase := range testCases {
		t.Run(fmt.Sprintf("%q", testCase.input), func(t *testing.T) {
			assert.Equal(t, testCase.want, normalizeWebBasePath(testCase.input))
		})
	}
}

func TestReloadPrefersFirstAvailableBaseDir(t *testing.T) {
	dir := t.TempDir()
	configDir := filepath.Join(dir, "config")
	repoDir := filepath.Join(dir, "repo")

	require.NoError(t, os.MkdirAll(configDir, 0o755), "create config dir")
	require.NoError(t, os.MkdirAll(repoDir, 0o755), "create repo dir")

	configStacksPath := filepath.Join(configDir, "stacks.yaml")
	repoStacksPath := filepath.Join(repoDir, "stacks.yaml")

	configStacks := []byte(`
stacks:
  - name: from-config
    composeFile: app.yaml
`)
	repoStacks := []byte(`
stacks:
  - name: from-repo
    composeFile: app.yaml
`)

	require.NoError(t, os.WriteFile(configStacksPath, configStacks, 0o600), "write config stacks")
	require.NoError(t, os.WriteFile(repoStacksPath, repoStacks, 0o600), "write repo stacks")

	cfg := &Config{
		Spec: Spec{
			GitOps: GitOpsSpec{Stacks: StacksSourceSpec{
				File: "./stacks.yaml",
			}},
		},
	}

	changed, err := cfg.Reload(repoDir, configDir)
	require.NoError(t, err, "reload stacks")
	assert.True(t, changed)
	stacks := cfg.Stacks()
	require.Len(t, stacks, 1, "expected one stack")
	assert.Equal(t, "from-repo", stacks[0].Name, "expected stack from repo")
}

func TestReloadFallsBackToNextBaseDir(t *testing.T) {
	dir := t.TempDir()
	missingRepoDir := filepath.Join(dir, "repo")
	configDir := filepath.Join(dir, "config")
	require.NoError(t, os.MkdirAll(configDir, 0o755), "create config dir")

	configStacksPath := filepath.Join(configDir, "stacks.yaml")
	configStacks := []byte(`
stacks:
  - name: from-config
    composeFile: app.yaml
`)
	require.NoError(t, os.WriteFile(configStacksPath, configStacks, 0o600), "write config stacks")

	cfg := &Config{
		Spec: Spec{
			GitOps: GitOpsSpec{Stacks: StacksSourceSpec{
				File: "./stacks.yaml",
			}},
		},
	}

	changed, err := cfg.Reload(missingRepoDir, configDir)
	require.NoError(t, err, "reload stacks")
	assert.True(t, changed)
	stacks := cfg.Stacks()
	require.Len(t, stacks, 1, "expected one stack")
	assert.Equal(t, "from-config", stacks[0].Name, "expected stack from config")
}

func TestReloadNetworksPrefersFirstAvailableBaseDir(t *testing.T) {
	dir := t.TempDir()
	configDir := filepath.Join(dir, "config")
	repoDir := filepath.Join(dir, "repo")

	require.NoError(t, os.MkdirAll(configDir, 0o755), "create config dir")
	require.NoError(t, os.MkdirAll(repoDir, 0o755), "create repo dir")

	configNetworksPath := filepath.Join(configDir, "networks.yaml")
	repoNetworksPath := filepath.Join(repoDir, "networks.yaml")

	configNetworks := []byte(`
networks:
  - name: from-config
`)
	repoNetworks := []byte(`
networks:
  - name: from-repo
`)

	require.NoError(t, os.WriteFile(configNetworksPath, configNetworks, 0o600), "write config networks")
	require.NoError(t, os.WriteFile(repoNetworksPath, repoNetworks, 0o600), "write repo networks")
	for _, baseDir := range []string{configDir, repoDir} {
		require.NoError(t, os.WriteFile(filepath.Join(baseDir, "stacks.yaml"), []byte(`
stacks:
  - name: app
    composeFile: app.yaml
`), 0o600), "write stacks")
	}

	cfg := &Config{
		Spec: Spec{
			GitOps: GitOpsSpec{
				Stacks: StacksSourceSpec{File: "./stacks.yaml"},
				Networks: NetworksSourceSpec{
					File: "./networks.yaml",
				},
			},
		},
	}

	changed, err := cfg.Reload(repoDir, configDir)
	require.NoError(t, err, "reload networks")
	assert.True(t, changed)
	networks := cfg.Networks()
	require.Len(t, networks, 1, "expected one network")
	assert.Equal(t, "from-repo", networks[0].Name, "expected network from repo")
}

func TestLoadFailsOnManagedNetworkLabelNotTrue(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	networksPath := filepath.Join(dir, "networks.yaml")
	networksPayload := []byte(`
networks:
  - name: app_backend
    labels:
      org.swarm-deploy.network.managed: "false"
`)
	require.NoError(t, os.WriteFile(networksPath, networksPayload, 0o600), "write networks file")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
  stacks:
    file: ./stacks.yaml
  networks:
    file: ./networks.yaml
`)
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	_, err := Load(configPath)
	require.Error(t, err, "expected error")
	assert.Contains(
		t,
		err.Error(),
		`labels["org.swarm-deploy.network.managed"] must be "true"`,
		"unexpected error",
	)
}

func TestLoadFailsOnCustomNotificationWithoutURLInNotificationsEvents(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml

notifications:
  events:
    DeploySuccess:
      custom:
        - name: audit
`)
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	_, err := Load(configPath)
	require.Error(t, err, "expected error")
	assert.Contains(
		t,
		err.Error(),
		`notifications.events["DeploySuccess"].custom[0].url or urlEnv is required`,
		"unexpected error",
	)
}

func TestLoadFailsOnUnknownNotificationEventType(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml

notifications:
  events:
    unknownEvent:
      custom:
        - name: audit
          url: https://example.com/hook
`)
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	_, err := Load(configPath)
	require.Error(t, err, "expected error")
	assert.Contains(t, err.Error(), `notifications.events["unknownEvent"] has unknown or non-public event type`, "unexpected error")
}

func TestLoadAcceptsRetiredNotificationRoute(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "swarm-deploy.yaml")
	require.NoError(t, os.WriteFile(configPath, []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml
notifications:
  events:
    SendNotificationFailed:
      custom:
        - name: audit
          url: https://example.com/hook
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(configPath), "stacks.yaml"), []byte("stacks: []\n"), 0o600))

	_, err := Load(configPath)
	require.NoError(t, err)
}

func TestLoadValidatesNotificationTemplates(t *testing.T) {
	tests := []struct {
		name      string
		event     string
		message   string
		wantError string
	}{
		{name: "valid", message: `{{ .Status }} {{ .StackName }} {{ date "2006-01-02" .OccurredAt }}`},
		{name: "condition and optional value", message: `{{ if .Commit }}{{ .Commit }}{{ else }}ok{{ end }}`},
		{name: "short orphan revision", event: "StackOrphaned", message: `{{ .StackName }} {{ slice .Revision 0 7 }}`},
		{name: "short deletion revision", event: "StackDeleted", message: `{{ .RequestID }} {{ slice .Revision 0 7 }}`},
		{name: "syntax error", message: `{{ if }}`, wantError: "parse template"},
		{name: "unknown field", message: `{{ .Stack }}`, wantError: `can't evaluate field Stack`},
		{name: "unknown nested field", message: `{{ (index .Services 0).Digest }}`, wantError: "can't evaluate field Digest"},
		{name: "unknown function", message: `{{ timestamp .OccurredAt }}`, wantError: `function "timestamp" not defined`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte(`
stacks:
  - name: app
    composeFile: app.yaml
`), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "telegram-token"), []byte("12345:ABCDEF"), 0o600))
			event := test.event
			if event == "" {
				event = "DeploySuccess"
			}
			configPayload := fmt.Sprintf(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml

notifications:
  messengers:
    telegram:
      botTokenPath: %s
      chats:
        default:
          id: "-1001234567890"
  events:
    %s:
      telegram:
        - message: %q
`, filepath.Join(dir, "telegram-token"), event, test.message)
			configPath := filepath.Join(dir, "swarm-deploy.yaml")
			require.NoError(t, os.WriteFile(configPath, []byte(configPayload), 0o600))

			_, err := Load(configPath)
			if test.wantError == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), fmt.Sprintf(`notifications.events[%q].telegram[0].message: invalid template`, event))
			assert.Contains(t, err.Error(), test.wantError)
		})
	}
}

func TestLoadFailsWhenAssistantEnabledWithoutTokenPath(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml

assistant:
  enabled: true
  model:
    name: gpt-4o-mini
`)
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	_, err := Load(configPath)
	require.Error(t, err, "expected error")
	assert.Contains(
		t,
		err.Error(),
		"assistant.model.openai.apiTokenPath is required when assistant.enabled=true",
		"unexpected error",
	)
}

func TestLoadFailsWhenAssistantTemperatureIsInvalid(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	tokenPath := filepath.Join(dir, "assistant_token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("token-value"), 0o600), "write assistant token")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(fmt.Sprintf(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml

assistant:
  enabled: true
  model:
    name: gpt-4o-mini
    openai:
      apiTokenPath: %s
      temperature: "oops"
`, tokenPath))
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	_, err := Load(configPath)
	require.Error(t, err, "expected error")
	assert.Contains(t, err.Error(), "assistant.model.openai.temperature", "unexpected error")
}

func TestLoadFailsWhenAssistantMaxTokensIsNegative(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	tokenPath := filepath.Join(dir, "assistant_token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("token-value"), 0o600), "write assistant token")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(fmt.Sprintf(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml

assistant:
  enabled: true
  model:
    name: gpt-4o-mini
    openai:
      apiTokenPath: %s
      maxTokens: -1
`, tokenPath))
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	_, err := Load(configPath)
	require.Error(t, err, "expected error")
	assert.Contains(t, err.Error(), "assistant.model.openai.maxTokens must be > 0", "unexpected error")
}

func TestLoadAllowsInvalidAssistantModelWhenDisabled(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	tokenPath := filepath.Join(dir, "assistant_token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("token-value"), 0o600), "write assistant token")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(fmt.Sprintf(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml

assistant:
  enabled: false
  tools: ["deploy_sync_trigger", " "]
  model:
    name: ""
    openai:
      apiTokenPath: %s
      temperature: "not-a-number"
      maxTokens: -1
`, tokenPath))
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	_, err := Load(configPath)
	require.NoError(t, err, "assistant config must be ignored when disabled")
}

func TestLoadAppliesDefaultAssistantConversationInMemoryTTL(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	tokenPath := filepath.Join(dir, "assistant_token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("token-value"), 0o600), "write assistant token")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(fmt.Sprintf(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml

assistant:
  enabled: true
  model:
    name: gpt-4o-mini
    openai:
      apiTokenPath: %s
`, tokenPath))
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	assert.Equal(
		t,
		defaultAssistantConversationInMemoryTTL,
		cfg.Spec.Assistant.Conversation.Storage.InMemory.TTL.Value,
		"expected default assistant conversation storage ttl",
	)
	assert.Empty(t, cfg.Spec.Assistant.Model.EmbeddingName, "omitted embeddingName disables embeddings")
}

func TestLoadUsesAssistantConversationInMemoryTTLSpecifiedInConfig(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	tokenPath := filepath.Join(dir, "assistant_token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("token-value"), 0o600), "write assistant token")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(fmt.Sprintf(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml

assistant:
  enabled: true
  conversation:
    storage:
      inMemory:
        ttl: 90m
  model:
    name: gpt-4o-mini
    openai:
      apiTokenPath: %s
`, tokenPath))
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	assert.Equal(
		t,
		90*time.Minute,
		cfg.Spec.Assistant.Conversation.Storage.InMemory.TTL.Value,
		"expected assistant conversation storage ttl from config",
	)
}

func TestLoadUsesAssistantEmbeddingModelNameFromConfig(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	tokenPath := filepath.Join(dir, "assistant_token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("token-value"), 0o600), "write assistant token")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(fmt.Sprintf(`
gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: ./stacks.yaml

assistant:
  enabled: true
  model:
    name: gpt-4o-mini
    embeddingName: text-embedding-3-small
    openai:
      apiTokenPath: %s
`, tokenPath))
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	assert.Equal(
		t,
		"text-embedding-3-small",
		cfg.Spec.Assistant.Model.EmbeddingName,
		"expected assistant embedding model name from config",
	)
}

func TestLoadFailsWhenGitHTTPAuthCredentialsAreMissing(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(`
gitops:
  git:
    repository: https://example.com/repo.git
    auth:
      type: http
  stacks:
    file: ./stacks.yaml
`)
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	_, err := Load(configPath)
	require.Error(t, err, "expected error")
	assert.Contains(t, err.Error(), "gitops.git.auth.http requires username+passwordPath or tokenPath", "unexpected error")
}

func TestLoadFailsWhenGitHTTPAuthHasBothPasswordAndToken(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	passwordPath := filepath.Join(dir, "git_password")
	require.NoError(t, os.WriteFile(passwordPath, []byte("secret"), 0o600), "write git password")
	tokenPath := filepath.Join(dir, "git_token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("token-value"), 0o600), "write git token")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(fmt.Sprintf(`
gitops:
  git:
    repository: https://example.com/repo.git
    auth:
      type: http
      http:
        username: robot
        passwordPath: %s
        tokenPath: %s
  stacks:
    file: ./stacks.yaml
`, passwordPath, tokenPath))
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	_, err := Load(configPath)
	require.Error(t, err, "expected error")
	assert.Contains(
		t,
		err.Error(),
		"gitops.git.auth.http.tokenPath and gitops.git.auth.http.passwordPath are mutually exclusive",
		"unexpected error",
	)
}

func TestLoadSupportsGitHTTPAuthWithTokenOnly(t *testing.T) {
	dir := t.TempDir()

	stacksPath := filepath.Join(dir, "stacks.yaml")
	stacksPayload := []byte(`
stacks:
  - name: app
    composeFile: app/docker-compose.yml
`)
	require.NoError(t, os.WriteFile(stacksPath, stacksPayload, 0o600), "write stacks file")

	tokenPath := filepath.Join(dir, "git_token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("token-value"), 0o600), "write git token")

	configPath := filepath.Join(dir, "swarm-deploy.yaml")
	configPayload := []byte(fmt.Sprintf(`
gitops:
  git:
    repository: https://example.com/repo.git
    auth:
      type: http
      http:
        tokenPath: %s
  stacks:
    file: ./stacks.yaml
`, tokenPath))
	require.NoError(t, os.WriteFile(configPath, configPayload, 0o600), "write config file")

	cfg, err := Load(configPath)
	require.NoError(t, err, "load config")
	assert.Equal(t, "oauth2", cfg.Spec.GitOps.Git.Auth.HTTP.ResolveUsername(), "expected oauth2 fallback for token auth")
	assert.Equal(t, "token-value", cfg.Spec.GitOps.Git.Auth.HTTP.ResolvePassword(), "expected token as password")
}
