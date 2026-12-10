package service

import (
	"context"
	"testing"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/enrichment/metadata"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestBootstrapImportsOrdinaryServicesOnce(t *testing.T) {
	for _, tc := range []struct {
		name, stack, service string
		managed              bool
	}{
		{"managed stack", "app", "api", true},
		{"external stack", "app", "api", false},
		{"standalone", "", "standalone", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db, err := storage.OpenSQLite(t.Context(), t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			store := modelstore.NewSQLStore(db)
			manager := swarm.NewMockServiceManager(ctrl)
			images := swarm.NewMockImageManager(ctrl)
			configs := swarm.NewMockConfigManager(ctrl)
			publisher := dispatcher.NewMockDispatcher(ctrl)
			labels := map[string]string{}
			if tc.managed {
				labels[labelsdict.ServiceManagedLabelKey] = "true"
			}
			full := tc.service
			if tc.stack != "" {
				full = tc.stack + "_" + tc.service
			}
			ordinary := swarm.StackService{ID: "docker-id", Name: tc.service, Stack: tc.stack,
				FullName: full, Image: "nginx:1", Labels: labels,
				ServiceSpec: dockerswarm.ServiceSpec{Annotations: dockerswarm.Annotations{Labels: labels},
					TaskTemplate: dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Image: "nginx:1",
						Env: []string{"TOKEN=private-value"}, Configs: []*dockerswarm.ConfigReference{
							{ConfigID: "broken-config", File: &dockerswarm.ConfigReferenceFileTarget{Name: "/etc/nginx/conf.d/default.conf"}},
						}}},
				},
			}
			// A leftover job has sensitive environment and a distinct image: neither may be read.
			job := ordinary
			job.ID = "init-job"
			job.Image = "private-job-image"
			job.Labels = map[string]string{labelsdict.InitJobName: ""}
			manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).
				Return([]swarm.StackService{job, ordinary}, nil).Times(2)
			images.EXPECT().Get(gomock.Any(), "nginx:1").Return(swarm.Image{}, assert.AnError).Times(2)
			configs.EXPECT().Get(gomock.Any(), "broken-config").Return(swarm.Config{}, assert.AnError).Times(2)
			publisher.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{}).Return(nil).Times(1)
			bootstrap := NewBootstrapper(store, &swarm.Swarm{Services: manager, Images: images, Configs: configs},
				metadata.NewExtractor(), db, publisher)
			bootstrap.Run(t.Context())
			all, err := store.ReadAll(t.Context())
			require.NoError(t, err)
			require.Len(t, all, 1)
			assert.Equal(t, "docker-id", all[0].DockerID)
			assert.Equal(t, full, all[0].FullName)
			assert.Equal(t, tc.managed, all[0].Managed)
			assert.Equal(t, tc.stack, all[0].Stack)
			assert.Equal(t, "nginx:1", all[0].Spec.Image)
			bootstrap.Run(t.Context()) // same snapshot must not publish again
		})
	}
}

func TestBootstrapFailuresPreserveCatalog(t *testing.T) {
	for _, tc := range []struct {
		name      string
		listFails bool
	}{
		{"Docker list failure", true}, {"publication failure", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db, err := storage.OpenSQLite(t.Context(), t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			store := modelstore.NewSQLStore(db)
			old := []model.Info{{Stack: "old", Name: "api"}}
			require.NoError(t, store.ReplaceStack(t.Context(), "old", old))
			manager := swarm.NewMockServiceManager(ctrl)
			publisher := dispatcher.NewMockDispatcher(ctrl)
			if tc.listFails {
				manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return(nil, assert.AnError)
			} else {
				manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return(nil, nil)
				publisher.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{}).Return(assert.AnError)
			}
			NewBootstrapper(store, &swarm.Swarm{Services: manager}, metadata.NewExtractor(), db, publisher).Run(t.Context())
			all, err := store.ReadAll(t.Context())
			require.NoError(t, err)
			assert.Equal(t, old, all)
		})
	}
}

func TestBootstrapSnapshotAndOutboxDeliveryAreAtomic(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := modelstore.NewSQLStore(db)
	require.NoError(t, store.ReplaceStack(t.Context(), "old", []model.Info{{Stack: "old", Name: "api"}}))
	manager := swarm.NewMockServiceManager(ctrl)
	publisher := dispatcher.NewMockDispatcher(ctrl)
	manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return(nil, nil)
	publisher.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{}).DoAndReturn(
		func(ctx context.Context, _ events.Event) error {
			all, readErr := store.ReadAll(ctx)
			require.NoError(t, readErr)
			assert.Empty(t, all, "publisher must observe the replacement in the same transaction")
			return nil
		})
	NewBootstrapper(store, &swarm.Swarm{Services: manager}, metadata.NewExtractor(), db, publisher).Run(t.Context())
	all, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	assert.Empty(t, all)
}

func TestBootstrapEnrichmentUsesListedMetadata(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := modelstore.NewSQLStore(db)
	manager := swarm.NewMockServiceManager(ctrl)
	images := swarm.NewMockImageManager(ctrl)
	publisher := dispatcher.NewMockDispatcher(ctrl)
	listed := swarm.StackService{ID: "id", Name: "api", FullName: "app_api", Stack: "app", Image: "nginx:1",
		Labels: map[string]string{labelsdict.ServiceDescription: "API from service labels"},
		ServiceSpec: dockerswarm.ServiceSpec{TaskTemplate: dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{
			Image: "nginx:1", Labels: map[string]string{labelsdict.ServiceType: "monitoring"},
			Env: []string{"PRIVATE=secret"},
		}}},
	}
	manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return([]swarm.StackService{listed}, nil)
	images.EXPECT().Get(gomock.Any(), "nginx:1").Return(swarm.Image{
		Labels: map[string]string{"org.opencontainers.image.source": "https://github.com/acme/api"},
	}, nil)
	publisher.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{}).Return(nil)
	NewBootstrapper(store, &swarm.Swarm{Services: manager, Images: images}, metadata.NewExtractor(), db, publisher).Run(t.Context())
	info, found, err := store.Find(t.Context(), "app", "api")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "API from service labels", info.Description)
	assert.Equal(t, "monitoring", string(info.Type))
	assert.Equal(t, "https://github.com/acme/api", info.RepositoryURL)
	assert.Equal(t, "secret", info.Environment["PRIVATE"])
}
