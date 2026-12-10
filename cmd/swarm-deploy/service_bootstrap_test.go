package main

import (
	"testing"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/rag"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/enrichment/metadata"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/modelstore"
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
	store := modelstore.NewSQLStore(db)
	cache := assistantrepository.NewEmbeddingRepository(db)
	require.NoError(t, cache.Replace(t.Context(), []rag.Embedding{{Stack: "old", Service: "removed", Dimensions: 2, Vector: []float64{1, 0}}}))
	bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
	embedder := llm.NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(2)).Return([][]float64{{1, 0}, {0, 1}}, llm.Usage{}, nil)
	observer := rag.NewMockObserver(ctrl)
	observer.EXPECT().RecordEmbeddingDocuments("generated", 2)
	observer.EXPECT().RecordEmbeddingDocuments("reused", 0)
	observer.EXPECT().RecordIndexRebuild("success", 2, gomock.Any(), gomock.Any())
	consumer := rag.NewIndexSubscriber(store, embedder, "model", "https://example.test", rag.NewIndex(), cache, observer)
	require.NoError(t, bus.Subscribe(events.TypeNameServiceCatalogUpdated, "assistant-rag-index", dispatcher.External(consumer)))
	manager := swarm.NewMockServiceManager(ctrl)
	images := swarm.NewMockImageManager(ctrl)
	ordinary := swarm.StackService{ID: "external-id", Name: "api", FullName: "app_api", Stack: "app", Image: "nginx:1",
		ServiceSpec: dockerswarm.ServiceSpec{TaskTemplate: dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Image: "nginx:1"}}}}
	standalone := ordinary
	standalone.ID, standalone.Name, standalone.Stack, standalone.FullName = "standalone-id", "standalone", "", "standalone"
	job := ordinary
	job.ID, job.Name = "job-id", "job"
	job.Labels = map[string]string{labelsdict.InitJobName: "job"}
	manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return([]swarm.StackService{ordinary, standalone, job}, nil)
	images.EXPECT().Get(gomock.Any(), "nginx:1").Return(swarm.Image{}, swarm.ErrImageNotFound).Times(2)
	service.NewBootstrapper(store, &swarm.Swarm{Services: manager, Images: images}, metadata.NewExtractor(), db, bus).Run(t.Context())
	entries, err := cache.ReadAll(t.Context())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "removed", entries[0].Service, "publication must not invoke Assistant inline")
	processed, err := bus.ProcessNext(t.Context())
	require.NoError(t, err)
	require.True(t, processed)
	entries, err = cache.ReadAll(t.Context())
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "standalone", entries[0].Service)
	assert.Empty(t, entries[0].Stack)
	assert.Equal(t, "api", entries[1].Service)
	processed, err = bus.ProcessNext(t.Context())
	require.NoError(t, err)
	assert.False(t, processed)
}
