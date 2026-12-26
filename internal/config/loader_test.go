package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

const minimalRuntimeYAML = `gitops:
  git:
    repository: https://example.com/repo.git
  stacks:
    file: stacks.yaml
`

func TestLoadRejectsUnknownRuntimeFields(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		key  string
	}{
		{"unknown root", "unknown: true\n", "unknown"},
		{"legacy git", "git: {}\n", "git"},
		{"legacy swarm", "swarm: {}\n", "swarm"},
		{"short database form", "database: {dsn: primary.sqlite}\n", "dsn"},
		{"removed init jobs timeout", "initJobsTimeout: 10m\n", "initJobsTimeout"},
		{"legacy nested timeout", "gitops: {git: {pullTimeout: 2m}}\n", "pullTimeout"},
		{"legacy poll interval", "gitops: {sync: {pollInterval: 30s}}\n", "pollInterval"},
		{"legacy downward", "gitops: {downward: {enabled: true}}\n", "downward"},
		{"legacy rotation identity", "gitops: {resourceRotation: {age: {}}}\n", "age"},
		{"nested struct", "gitops: {sync: {policy: {image: {tag: {typo: true}}}}}\n", "typo"},
		{"sequence element", "gitops: {sync: {webhook: {auth: [{typo: true}]}}}\n", "typo"},
		{"optional tracing", "system: {tracing: {exporter: {authentication: {typo: x}}}}\n", "typo"},
		{"legacy notifications", "notifications: {on: {DeploySuccess: {}}}\n", "on"},
		{"release management nested field", "releaseManagement: {typo: true}\n", "typo"},
		{"notification event route", "notifications: {events: {DeploySuccess: {telegram: [{typo: x}]}}}\n", "typo"},
		{"notification chat", "notifications: {messengers: {telegram: {chats: {ops: {typo: x}}}}}\n", "typo"},
		{"second document", minimalRuntimeYAML + "---\nunknown: true\n", "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeRuntimeYAML(t, tt.yaml))
			var typeErr *yaml.TypeError
			require.ErrorAs(t, err, &typeErr)
			assert.ErrorContains(t, err, "field "+tt.key+" not found")
		})
	}
}

func TestLoadRejectsMalformedCustomValues(t *testing.T) {
	for _, tt := range []struct {
		name string
		yaml string
	}{
		{"duration mapping", "deployments: {pollInterval: {typo: 2s}}\n"},
		{"file mapping", "gitops: {secrets: {age: {identityFile: {typo: /tmp/identity}}}}\n"},
		{"environment mapping", "system: {tracing: {exporter: {headers: {x-tenant: {typo: x}}}}}\n"},
		{"chat names mapping", "notifications: {events: {DeploySuccess: {telegram: [{chats: {typo: x}}]}}}\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeRuntimeYAML(t, tt.yaml))
			require.ErrorContains(t, err, "decode config yaml")
		})
	}
}

func TestLoadSystemLanguage(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want Language
	}{
		{name: "absent", want: LanguageEnglish},
		{name: "English", yaml: "system: {language: en}\n", want: LanguageEnglish},
		{name: "Russian", yaml: "system: {language: ru}\n", want: LanguageRussian},
		{name: "old English value", yaml: "system: {language: english}\n"},
		{name: "old Russian value", yaml: "system: {language: russian}\n"},
		{name: "unsupported", yaml: "system: {language: fr}\n"},
		{name: "empty", yaml: "system: {language: ''}\n"},
		{name: "mapping", yaml: "system: {language: {name: ru}}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(writeRuntimeYAML(t, minimalRuntimeYAML+tt.yaml))
			if tt.want == "" {
				require.ErrorContains(t, err, `system.language must be "en" or "ru"`)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg.Spec.System.Language)
		})
	}
}

func TestLoadSystemTimezone(t *testing.T) {
	tests := []struct {
		name      string
		yaml      string
		wantName  string
		wantError string
	}{
		{name: "absent", wantName: "UTC"},
		{name: "UTC", yaml: "system: {timezone: UTC}\n", wantName: "UTC"},
		{name: "Moscow", yaml: "system: {timezone: Europe/Moscow}\n", wantName: "Europe/Moscow"},
		{name: "Amsterdam with DST", yaml: "system: {timezone: Europe/Amsterdam}\n", wantName: "Europe/Amsterdam"},
		{name: "unknown", yaml: "system: {timezone: Mars/Colony-1}\n", wantError: "is not a valid IANA timezone"},
		{name: "empty", yaml: "system: {timezone: ''}\n", wantError: "system.timezone must not be empty"},
		{name: "mapping", yaml: "system: {timezone: {name: Europe/Moscow}}\n", wantError: "must be an IANA timezone name"},
		{name: "Local", yaml: "system: {timezone: Local}\n", wantError: "system.timezone must not be Local"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			cfg, err := Load(writeRuntimeYAML(t, minimalRuntimeYAML+testCase.yaml))
			if testCase.wantError != "" {
				require.ErrorContains(t, err, testCase.wantError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.wantName, cfg.Spec.System.Timezone.Name())
			assert.Equal(t, testCase.wantName, cfg.Spec.System.Timezone.Location().String())
		})
	}
}

func TestLoadRuntimeModuleDefaults(t *testing.T) {
	cfg, err := Load(writeRuntimeYAML(t, minimalRuntimeYAML))
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, cfg.Spec.GitOps.Git.Pull.Interval.Value)
	assert.Equal(t, 2*time.Minute, cfg.Spec.GitOps.Git.Pull.Timeout.Value)
	assert.Equal(t, time.Minute, cfg.Spec.GitOps.Sync.Interval.Value)
	assert.Equal(t, 1, cfg.Spec.GitOps.Sync.Parallelism)
	assert.Equal(t, 2*time.Second, cfg.Spec.Deployments.PollInterval.Value)
	assert.Equal(t, 10*time.Minute, cfg.Spec.Deployments.InitJobs.MaxDuration.Value)
	assert.Equal(t, 500, cfg.Spec.Event.History.Capacity)
	assert.False(t, cfg.Spec.GitOps.Injection.Downward.Enabled)
	assert.Empty(t, cfg.Spec.GitOps.Secrets.Age.IdentityFile.Path)
	assert.Empty(t, cfg.Spec.GitOps.Networks.File)
	assert.Nil(t, cfg.Spec.System.Tracing)
	assert.Equal(t, "UTC", cfg.Spec.System.Timezone.Name())
	assert.False(t, cfg.Spec.ReleaseManagement.Enabled)
}

func TestLoadDatabasePaths(t *testing.T) {
	absolutePath := filepath.Join(t.TempDir(), "primary.sqlite")
	for _, testCase := range []struct {
		name          string
		assistant     bool
		database      string
		wantDefault   string
		wantAssistant string
		wantError     string
	}{
		{name: "omitted", assistant: true},
		{
			name: "default only", database: "database: {default: {dsn: data/primary.sqlite}}\n",
			wantDefault: "data/primary.sqlite",
		},
		{
			name: "assistant only", assistant: true, database: "database: {assistant: {dsn: data/assistant.sqlite}}\n",
			wantAssistant: "data/assistant.sqlite",
		},
		{
			name: "split", assistant: true,
			database:    fmt.Sprintf("database: {default: {dsn: %q}, assistant: {dsn: data/assistant.sqlite}}\n", absolutePath),
			wantDefault: absolutePath, wantAssistant: "data/assistant.sqlite",
		},
		{
			name: "disabled ignores assistant path", database: "database: {assistant: {dsn: 'file:assistant.sqlite?mode=rwc'}}\n",
		},
		{
			name: "SQLite URI", assistant: true, database: "database: {assistant: {dsn: 'file:assistant.sqlite?mode=rwc'}}\n",
			wantError: "database.assistant.dsn: must be a SQLite file path",
		},
		{
			name: "empty default DSN", database: "database: {default: {dsn: ''}}\n",
			wantError: "database.default.dsn: must not be empty",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			token := filepath.Join(t.TempDir(), "token")
			require.NoError(t, os.WriteFile(token, []byte("test-token"), 0o600))
			runtime := writeRuntimeYAML(t, minimalRuntimeYAML+testCase.database+fmt.Sprintf(`assistant:
  enabled: %t
  model:
    name: test-model
    openai:
      apiTokenPath: %q
`, testCase.assistant, token))
			cfg, err := Load(runtime)
			if testCase.wantError != "" {
				require.ErrorContains(t, err, testCase.wantError)
				return
			}
			require.NoError(t, err)
			configDir := filepath.Dir(runtime)
			assert.Equal(t, configRelativePath(configDir, testCase.wantDefault), cfg.Spec.Database.Default.DSN)
			assert.Equal(t, configRelativePath(configDir, testCase.wantAssistant), cfg.Spec.Database.Assistant.DSN)
		})
	}
}

func configRelativePath(configDir, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(configDir, path)
}

func TestLoadRuntimeModuleOverrides(t *testing.T) {
	t.Setenv("SD_TEST_TENANT", "ops")
	cfg, err := Load(writeRuntimeYAML(t, `gitops:
  git:
    repository: https://example.com/repo.git
    pull:
      interval: 12s
  stacks:
    file: stacks.yaml
deployments:
  pollInterval: 250ms
  initJobs:
    maxDuration: 3m
event:
  history:
    capacity: 12
releaseManagement:
  enabled: true
system:
  log:
    level: debug
  tracing:
    transport: grpc
    exporter:
      endpoint: http://otel:4317
      headers:
        x-arbitrary-tenant: $SD_TEST_TENANT
notifications:
  events:
    DeploySuccess:
      custom:
        - name: hook
          url: https://example.com/hook
          method: POST
          header:
            X-Arbitrary-Header: example
`))
	require.NoError(t, err)
	assert.Equal(t, 12*time.Second, cfg.Spec.GitOps.Git.Pull.Interval.Value)
	assert.Equal(t, 250*time.Millisecond, cfg.Spec.Deployments.PollInterval.Value)
	assert.Equal(t, 3*time.Minute, cfg.Spec.Deployments.InitJobs.MaxDuration.Value)
	assert.Equal(t, 12, cfg.Spec.Event.History.Capacity)
	assert.True(t, cfg.Spec.ReleaseManagement.Enabled)
	assert.Equal(t, "DEBUG", cfg.Spec.System.Log.Level.String())
	require.NotNil(t, cfg.Spec.System.Tracing)
	assert.Equal(t, "ops", cfg.Spec.System.Tracing.Exporter.Headers["x-arbitrary-tenant"].Value)
	require.Len(t, cfg.Spec.Notifications.Events["DeploySuccess"].Custom, 1)
	assert.Equal(t, "example", cfg.Spec.Notifications.Events["DeploySuccess"].Custom[0].Header["X-Arbitrary-Header"])
}

func writeRuntimeYAML(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "swarm-deploy.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestLoadRejectsInvalidTrustedProxies(t *testing.T) {
	for _, tt := range []struct {
		name, proxy, wantError string
	}{
		{"not a list", "loginHeader: X-User, trustedProxies: 192.0.2.1", "trustedProxies must be a list"},
		{"invalid IP", "loginHeader: X-User, trustedProxies: [192.0.2.1, 192.0.2.256]", "trustedProxies[1]"},
		{"invalid CIDR", "loginHeader: X-User, trustedProxies: [192.0.2.0/33]", "trustedProxies[0]"},
		{"blank entry", "loginHeader: X-User, trustedProxies: [' ']", "trustedProxies[0]"},
		{"null entry", "loginHeader: X-User, trustedProxies: [null]", "trustedProxies[0]"},
		{"missing login header", "trustedProxies: [192.0.2.1]", "trustedProxies requires loginHeader"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := minimalRuntimeYAML + "web:\n  security:\n    authentication:\n      authProxy: {" + tt.proxy + "}\n"
			_, err := Load(writeRuntimeYAML(t, data))
			require.ErrorContains(t, err, "web.security.authentication.authProxy."+tt.wantError)
		})
	}
}
