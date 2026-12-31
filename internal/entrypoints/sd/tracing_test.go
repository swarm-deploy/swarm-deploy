package sd

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"go.opentelemetry.io/otel"
)

func TestBuildExporterDoesNotDiscloseMalformedEnvironmentCredentials(t *testing.T) {
	const credential = "exporter-credential-canary"
	t.Cleanup(func() { otel.SetLogger(logr.FromSlogHandler(slog.Default().Handler())) })

	for _, transport := range []string{config.TracingTransportHTTP, config.TracingTransportGRPC} {
		t.Run(transport, func(t *testing.T) {
			// Environment parsing happens during construction, even when YAML headers override it.
			t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "authorization="+credential+"%XX")
			var diagnostics strings.Builder
			otel.SetLogger(logr.FromSlogHandler(slog.NewTextHandler(&diagnostics, nil)))

			cfg := &config.TracingSpec{Transport: transport}
			cfg.Exporter.Endpoint.Value = "http://collector.invalid:4318"
			exporter, err := buildExporter(t.Context(), cfg)
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, exporter.Shutdown(context.Background())) })

			assert.NotEmpty(t, diagnostics.String())
			assert.NotContains(t, diagnostics.String(), credential)
		})
	}
}
