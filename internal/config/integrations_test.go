package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadTraceExplorer(t *testing.T) {
	for _, tc := range []struct{ endpoint, want string }{
		{"", ""}, {"infra_trace-explorer:9090", "infra_trace-explorer:9090"}, {"  trace-explorer:9090  ", "trace-explorer:9090"}, {"[::1]:9090", "[::1]:9090"},
		{"http://store:123", "-"}, {"x:0", "-"}, {"a:65536", "-"}, {":9090", "-"},
		{"x.invalid", "-"}, {"user:pass@store:9090", "-"}, {"grpc:///store:9090", "-"},
	} {
		t.Run(tc.endpoint, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			body := fmt.Sprintf(`gitops:
  git:
    repository: https://example.com/repo.git
  sync:
    mode: pull
  stacks:
    file: stacks.yaml
integrations:
  traceExplorer:
    endpoint: %q
`, tc.endpoint)
			require.NoError(t, os.WriteFile(path, []byte(body), 0600))
			cfg, err := Load(path)
			if tc.want == "-" {
				require.ErrorContains(t, err, "integrations.traceExplorer.endpoint")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.Spec.Integrations.TraceExplorer.Endpoint)
		})
	}
}
