package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cappuccinotm/slogx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer"
	sharedtracing "github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.opentelemetry.io/otel/trace"
)

func TestDeploymentModuleConfigMapsExplicitInputs(t *testing.T) {
	cfg := &config.Config{}
	cfg.Spec.Deployments.PollInterval.Value = 3 * time.Second
	cfg.Spec.Deployments.InitJobs.MaxDuration.Value = 4 * time.Minute
	cfg.Spec.GitOps.Secrets.Age.IdentityFile.Content = []byte("age-identity")
	cfg.Spec.GitOps.Sync.Policy.Prune = true

	actual := deploymentModuleConfig(cfg)

	assert.Equal(t, 3*time.Second, actual.PollInterval)
	assert.Equal(t, 4*time.Minute, actual.InitJobMaxDuration)
	assert.Equal(t, []byte("age-identity"), actual.AgeIdentity)
	assert.True(t, actual.GlobalPruneEnabled)
}

func TestLoggingMiddlewaresExcludeTraceIDWhenTracingDisabled(t *testing.T) {
	require.False(t, sharedtracing.Enabled())

	traceID := trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID,
		SpanID:  trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
	}))

	var output bytes.Buffer
	logger := slog.New(slogx.NewChain(
		slog.NewJSONHandler(&output, nil),
		loggingMiddlewares()...,
	))

	logger.InfoContext(ctx, "message")

	var record map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &record))
	assert.NotContains(t, record, "trace-id")
}

func TestRepositoryLogValueRemovesCredentialsFromMalformedURL(t *testing.T) {
	const secret = "top-secret-token"
	value := repositoryLogValue("https://robot:" + secret + "%zz@git.example.com/team/app.git")

	assert.NotContains(t, value, secret)
	assert.NotContains(t, value, "robot")
	assert.Regexp(t, `^repository-[0-9a-f]{16}$`, value)
}

func TestInitJobCleanupShutdownWaitsForFinalDeploymentsWithinBudget(t *testing.T) {
	for _, tc := range []struct {
		name          string
		syncDoneAfter time.Duration
		wantWait      time.Duration
	}{
		{"final deployment finishes", 2 * time.Second, 2 * time.Second},
		{"controller still running", 0, shutdownTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				runner := deployer.NewInitJobRunner(&swarm.Swarm{}, time.Second, time.Minute, &metrics.NopDeploys{})
				syncDone := make(chan struct{})
				worker := initJobCleanupEntrypoint(runner.RunCleanup, syncDone)
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				if tc.syncDoneAfter > 0 {
					time.AfterFunc(tc.syncDoneAfter, func() { close(syncDone) })
				}
				started := time.Now()
				require.NoError(t, worker.Run(ctx))
				assert.Equal(t, tc.wantWait, time.Since(started))
			})
		})
	}
}
