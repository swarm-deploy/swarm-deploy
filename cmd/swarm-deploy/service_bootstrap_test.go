package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	entrypoint "github.com/artarts36/go-entrypoint"
	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/rag"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application/metadata/enrichment"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application/subscriber"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestServiceBootstrapDeliversFullCatalogThroughOutbox(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := servicestore.NewSQLStore(db)
	require.NoError(t, store.ReplaceStack(t.Context(), "managed", []domain.Info{{
		Stack: "managed", Name: "protected", Image: "gitops:1", Environment: map[string]string{"TOKEN": "managed-secret"},
	}}))
	cache := assistantrepository.NewEmbeddingRepository(db)
	require.NoError(t, cache.Replace(t.Context(), []assistantdomain.Embedding{{Stack: "old", Service: "removed", Dimensions: 2, Vector: []float64{1, 0}}}))
	bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
	embedder := assistantdomain.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(3)).DoAndReturn(
		func(_ context.Context, _ string, documents []string) ([][]float64, assistantdomain.TokenUsage, error) {
			for _, document := range documents {
				assert.NotContains(t, document, "managed-secret")
				assert.NotContains(t, document, "external-secret")
			}
			return [][]float64{{1, 0}, {0, 1}, {1, 1}}, assistantdomain.TokenUsage{}, nil
		})
	observer := rag.NewMockObserver(ctrl)
	observer.EXPECT().RecordEmbeddingDocuments("generated", 3)
	observer.EXPECT().RecordEmbeddingDocuments("reused", 0)
	observer.EXPECT().RecordIndexRebuild("success", 3, gomock.Any(), gomock.Any())
	consumer := rag.NewIndexSubscriber(store, embedder, "model", "https://example.test", rag.NewIndex(), cache, observer)
	require.NoError(t, bus.Subscribe(events.TypeNameServiceCatalogUpdated, "assistant-rag-index", dispatcher.External(consumer)))
	manager := swarm.NewMockServiceManager(ctrl)
	images := swarm.NewMockImageManager(ctrl)
	ordinary := swarm.StackService{ID: "external-id", Name: "api", FullName: "app_api", Stack: "app", Image: "nginx:1",
		ServiceSpec: dockerswarm.ServiceSpec{TaskTemplate: dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Image: "nginx:1", Env: []string{"TOKEN=external-secret"}}}}}
	standalone := ordinary
	standalone.ID, standalone.Name, standalone.Stack, standalone.FullName = "standalone-id", "standalone", "", "standalone"
	job := ordinary
	job.ID, job.Name = "job-id", "job"
	job.Labels = map[string]string{labelsdict.InitJobName: "job"}
	manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return([]swarm.StackService{ordinary, standalone, job}, nil)
	images.EXPECT().Get(gomock.Any(), "nginx:1").Return(swarm.Image{}, swarm.ErrImageNotFound).Times(2)
	service.NewBootstrapper(application.NewCatalog(store, deploymentstore.NewStore(db), db, bus, &swarm.Swarm{Services: manager, Images: images}, enrichment.NewExtractor())).Run(t.Context())
	entries, err := cache.ReadAll(t.Context())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "removed", entries[0].Service, "publication must not invoke Assistant inline")
	processed, err := bus.ProcessNext(t.Context())
	require.NoError(t, err)
	require.True(t, processed)
	entries, err = cache.ReadAll(t.Context())
	require.NoError(t, err)
	require.Len(t, entries, 3)
	assert.Equal(t, "standalone", entries[0].Service)
	assert.Empty(t, entries[0].Stack)
	assert.Equal(t, "api", entries[1].Service)
	assert.Equal(t, "protected", entries[2].Service)
	assert.Equal(t, "managed", entries[2].Stack)
	processed, err = bus.ProcessNext(t.Context())
	require.NoError(t, err)
	assert.False(t, processed)
}

func TestBlockedBootstrapAllowsHTTPAndDeploymentAndPreservesGitOpsResult(t *testing.T) {
	for _, blockedStage := range []string{"list", "enrichment"} {
		t.Run(blockedStage, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db, err := storage.OpenSQLite(t.Context(), t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			store := servicestore.NewSQLStore(db)
			bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
			deployments := deploymentstore.NewStore(db)
			manager := swarm.NewMockServiceManager(ctrl)
			images := swarm.NewMockImageManager(ctrl)
			managers := &swarm.Swarm{Services: manager, Images: images}
			catalog := application.NewCatalog(store, deployments, db, bus, managers, enrichment.NewExtractor())
			require.NoError(t, bus.Subscribe(events.TypeNameDeploySuccess, "service-metadata",
				dispatcher.External(subscriber.NewSubscriber(catalog))))
			// Seed an external service to adopt, a neighbor to retain, and a stale managed service to remove.
			neighbor := domain.Info{Stack: "app", Name: "neighbor", Image: "external:1"}
			_, err = store.ReplaceUnmanagedSnapshot(t.Context(), []domain.Info{{Stack: "app", Name: "api", Image: "old:1"}, neighbor})
			require.NoError(t, err)
			require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{{Stack: "app", Name: "stale"}}))
			lifecycle := deploymentcontroller.NewService(db, bus)
			desired := compose.File{Compose: compose.Compose{Services: []compose.Service{{Name: "api", Image: "new:1"}}}}
			attempt, err := lifecycle.StartIfChanged(t.Context(), "app", "commit", desired, true,
				deploymentcontroller.StartOptions{TargetServices: desired.Compose.Services.Names()})
			require.NoError(t, err)
			require.NotNil(t, attempt)
			require.NoError(t, lifecycle.Complete(t.Context(), attempt.ID,
				deploymentcontroller.Completion{Outcome: deploymentcontroller.CompletionSucceeded}))

			blocked, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			pause := func(ctx context.Context) {
				close(blocked)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			listed := swarm.StackService{ID: "old-id", Stack: "app", Name: "api", FullName: "app_api", Image: "old:1"}
			manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).DoAndReturn(
				func(ctx context.Context, _ swarm.ListServicesFilter) ([]swarm.StackService, error) {
					if blockedStage == "list" {
						pause(ctx)
					}
					return []swarm.StackService{listed}, nil
				})
			images.EXPECT().Get(gomock.Any(), "old:1").DoAndReturn(func(ctx context.Context, _ string) (swarm.Image, error) {
				if blockedStage == "enrichment" {
					pause(ctx)
				}
				return swarm.Image{}, swarm.ErrImageNotFound
			})
			manager.EXPECT().GetStatus(gomock.Any(), swarm.NewServiceReference("app", "api")).Return(swarm.ServiceStatus{
				ID: "new-id", FullName: "app_api", Spec: swarm.ServiceSpec{Image: "new:1"},
			}, nil)
			images.EXPECT().Get(gomock.Any(), "new:1").Return(swarm.Image{}, swarm.ErrImageNotFound)
			bootstrapDone := make(chan struct{})
			bootstrap := serviceBootstrapEntrypoint(service.NewBootstrapper(catalog))
			bootstrapRun := bootstrap.Run
			bootstrap.Run = func(ctx context.Context) error { defer close(bootstrapDone); return bootstrapRun(ctx) }
			// Use the same HTTP entrypoint and runner lifecycle as the application.
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			address := listener.Addr().String()
			require.NoError(t, listener.Close())
			server := &http.Server{Addr: address, ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })}
			signalReady := make(chan chan os.Signal, 1)
			runner := entrypoint.NewRunner([]entrypoint.Entrypoint{
				bootstrap, entrypoint.HTTPServer("http", server), {Name: "events", Run: bus.Run},
			}, entrypoint.WithInterruptionListener(func(done chan os.Signal) { signalReady <- done }))
			runDone := make(chan error, 1)
			go func() { runDone <- runner.Run() }()
			signals := <-signalReady
			t.Cleanup(func() {
				unblock()
				signals <- syscall.SIGTERM
				select {
				case runErr := <-runDone:
					require.NoError(t, runErr)
				case <-time.After(5 * time.Second):
					t.Error("runner did not stop")
				}
			})
			select {
			case <-blocked:
			case <-time.After(5 * time.Second):
				t.Fatal("bootstrap did not start")
			}
			client := &http.Client{Timeout: time.Second}
			require.Eventually(t, func() bool {
				response, requestErr := client.Get("http://" + address)
				if requestErr != nil {
					return false
				}
				_ = response.Body.Close()
				return response.StatusCode == http.StatusNoContent
			}, 5*time.Second, 10*time.Millisecond, "HTTP must serve while bootstrap is blocked")
			require.Eventually(t, func() bool {
				info, readErr := store.Find(t.Context(), domain.Filter{Stacks: []string{"app"}, Name: "api"})
				return readErr == nil && info != nil && info.DockerID == "new-id"
			}, 5*time.Second, 10*time.Millisecond, "DeploySuccess must commit while bootstrap is blocked")
			select {
			case <-bootstrapDone:
				t.Fatal("bootstrap must still be blocked")
			default:
			}
			neighborFound, readErr := store.Exists(t.Context(), domain.Filter{Stacks: []string{"app"}, Name: "neighbor"})
			require.NoError(t, readErr)
			assert.True(t, neighborFound, "deployment preserves neighboring external services")
			staleFound, readErr := store.Exists(t.Context(), domain.Filter{Stacks: []string{"app"}, Name: "stale"})
			require.NoError(t, readErr)
			assert.False(t, staleFound, "deployment removes stale managed services")
			unblock()
			select {
			case <-bootstrapDone:
			case <-time.After(5 * time.Second):
				t.Fatal("bootstrap did not finish")
			}
			all, err := store.List(t.Context(), domain.Filter{})
			require.NoError(t, err)
			require.Len(t, all, 1, "full discovery removes the absent external neighbor; deployment already removed stale managed data")
			assert.Equal(t, "new:1", all[0].Image)
			assert.Equal(t, "new-id", all[0].DockerID)
			assert.True(t, all[0].Managed, "deployment assigns GitOps ownership")
			var owner string
			require.NoError(t, db.Get(t.Context(), &owner, "SELECT managed_by FROM services WHERE stack='app' AND name='api'"))
			assert.Equal(t, "gitops", owner)
		})
	}
}
