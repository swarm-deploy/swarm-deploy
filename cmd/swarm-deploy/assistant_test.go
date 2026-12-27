package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/rag"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func TestAssistantStorageOutagePreservesDeploymentsAndDrainsCatalogDeliveries(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "assistant.sqlite")
	require.NoError(t, os.WriteFile(path, []byte("damaged"), 0o600))
	dbs, err := storage.OpenSQLiteDatabases(ctx, dir, "", path, true)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dbs.Close()) })
	require.Error(t, dbs.AssistantError)
	queue := outbox.New(dbs.Default)
	// This delivery was already committed by a healthy process before the restart.
	require.NoError(t, queue.Publish(ctx, &events.ServiceCatalogUpdated{StackName: "old"},
		[]string{"assistant-rag-index"}, time.Now()))
	bus := dispatcher.NewOutboxDispatcher(queue)
	mod, err := initTestAssistant(t, dbs, bus)
	require.NoError(t, err)
	assert.Equal(t, assistant.StateUnavailable, mod.State)
	require.Nil(t, mod.Service)

	lifecycle := deploymentcontroller.NewService(dbs.Default, bus)
	desired := compose.File{Compose: compose.Compose{Services: []compose.Service{{Name: "api", Image: "new:1"}}}}
	attempt, err := lifecycle.StartIfChanged(ctx, "app", "commit", desired, true,
		deploymentcontroller.StartOptions{TargetServices: desired.Compose.Services.Names()})
	require.NoError(t, err)
	require.NotNil(t, attempt)
	require.NoError(t, lifecycle.Complete(ctx, attempt.ID,
		deploymentcontroller.Completion{Outcome: deploymentcontroller.CompletionSucceeded}))
	baseline, err := deploymentstore.NewStore(dbs.Default).BaselineDeploymentID(ctx, "app")
	require.NoError(t, err)
	assert.Equal(t, attempt.DeploymentID, baseline)

	require.NoError(t, bus.Publish(ctx, &events.ServiceCatalogUpdated{StackName: "app"}))
	for range 2 {
		processed, processErr := bus.ProcessNext(ctx)
		require.NoError(t, processErr)
		require.True(t, processed)
	}
	status, err := queue.InspectStatus(ctx, time.Now(), 1)
	require.NoError(t, err)
	assert.Zero(t, status.Deliveries.Total)
	assert.Zero(t, status.Publications)
}

func TestAssistantStartupOnlyIsolatesDedicatedCacheReadErrors(t *testing.T) {
	for _, tc := range []struct {
		name      string
		dedicated bool
		catalog   bool
	}{
		{"dedicated cache", true, false},
		{"shared cache", false, false},
		{"primary catalog", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := ""
			if tc.dedicated {
				path = filepath.Join(dir, "assistant.sqlite")
			}
			dbs, err := storage.OpenSQLiteDatabases(t.Context(), dir, "", path, true)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, dbs.Close()) })
			if tc.catalog {
				_, err = dbs.Default.Exec(t.Context(), "DROP TABLE services")
			} else {
				_, err = dbs.Assistant.Exec(t.Context(), "DROP TABLE assistant_rag_embeddings")
			}
			require.NoError(t, err)
			mod, err := initTestAssistant(t, dbs, dispatcher.NewOutboxDispatcher(outbox.New(dbs.Default)))
			switch {
			case tc.catalog:
				require.ErrorContains(t, err, "catalog_read_error")
				assert.NotErrorIs(t, err, rag.ErrCacheRead)
			case !tc.dedicated:
				require.ErrorIs(t, err, rag.ErrCacheRead)
			default:
				require.NoError(t, err)
				assert.Equal(t, assistant.StateUnavailable, mod.State)
			}
		})
	}
}

func initTestAssistant(t *testing.T, dbs *storage.SQLiteDatabases, bus dispatcher.Dispatcher) (*assistant.Module, error) {
	t.Helper()
	cfg := &config.Config{}
	cfg.Spec.Assistant.Enabled = true
	cfg.Spec.Assistant.Model.OpenAI.Temperature = "0"
	cfg.Spec.Assistant.Model.EmbeddingName = "model"
	localizer, err := texts.New("en")
	require.NoError(t, err)
	cnt := &container{
		Databases: dbs,
		Resources: &resources.Module{ServiceStore: servicestore.NewSQLStore(dbs.Default)},
		Event:     &event.Module{Dispatcher: bus},
		Metrics:   metrics.NewGroup(metrics.CreateGroupParams{Assistant: true}),
	}
	return assistant.InitModule(t.Context(), cfg, cnt, localizer, nil, nil, nil, nil, nil, nil)
}
