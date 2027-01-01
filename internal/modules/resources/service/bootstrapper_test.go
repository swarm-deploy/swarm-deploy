package service

import (
	"context"
	"testing"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application/metadata/enrichment"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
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
		{"external stack with managed label", "app", "api", true},
		{"external stack", "app", "api", false},
		{"standalone", "", "standalone", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db, err := storage.OpenSQLite(t.Context(), t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			store := servicestore.NewSQLStore(db)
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
			bootstrap := NewBootstrapper(application.NewCatalog(store, deploymentstore.NewStore(db), db, publisher, &swarm.Swarm{Services: manager, Images: images, Configs: configs}, enrichment.NewExtractor()))
			bootstrap.Run(t.Context())
			all, err := store.List(t.Context(), domain.ListFilter{})
			require.NoError(t, err)
			require.Len(t, all, 1)
			assert.Equal(t, "docker-id", all[0].DockerID)
			assert.Equal(t, full, all[0].FullName)
			assert.False(t, all[0].Managed, "discovery does not assign GitOps ownership")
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
			store := servicestore.NewSQLStore(db)
			old := []domain.Info{{Stack: "old", Name: "api"}}
			_, err = store.ReplaceUnmanagedSnapshot(t.Context(), old)
			require.NoError(t, err)
			manager := swarm.NewMockServiceManager(ctrl)
			publisher := dispatcher.NewMockDispatcher(ctrl)
			if tc.listFails {
				manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return(nil, assert.AnError)
			} else {
				manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return(nil, nil)
				publisher.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{}).Return(assert.AnError)
			}
			NewBootstrapper(application.NewCatalog(store, deploymentstore.NewStore(db), db, publisher, &swarm.Swarm{Services: manager}, enrichment.NewExtractor())).Run(t.Context())
			all, err := store.List(t.Context(), domain.ListFilter{})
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
	store := servicestore.NewSQLStore(db)
	_, err = store.ReplaceUnmanagedSnapshot(t.Context(), []domain.Info{{Stack: "old", Name: "api"}})
	require.NoError(t, err)
	manager := swarm.NewMockServiceManager(ctrl)
	publisher := dispatcher.NewMockDispatcher(ctrl)
	manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return(nil, nil)
	publisher.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{}).DoAndReturn(
		func(ctx context.Context, _ events.Event) error {
			all, readErr := store.List(ctx, domain.ListFilter{})
			require.NoError(t, readErr)
			assert.Empty(t, all, "publisher must observe the replacement in the same transaction")
			return nil
		})
	NewBootstrapper(application.NewCatalog(store, deploymentstore.NewStore(db), db, publisher, &swarm.Swarm{Services: manager}, enrichment.NewExtractor())).Run(t.Context())
	all, err := store.List(t.Context(), domain.ListFilter{})
	require.NoError(t, err)
	assert.Empty(t, all)
}

func TestBootstrapEnrichmentUsesListedMetadata(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := servicestore.NewSQLStore(db)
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
	NewBootstrapper(application.NewCatalog(store, deploymentstore.NewStore(db), db, publisher, &swarm.Swarm{Services: manager, Images: images}, enrichment.NewExtractor())).Run(t.Context())
	info, err := store.Find(t.Context(), domain.FindFilter{Stack: "app", Name: "api"})
	require.NoError(t, err)
	require.NotNil(t, info)
	assert.Equal(t, "API from service labels", info.Description)
	assert.Equal(t, "monitoring", string(info.Type))
	assert.Equal(t, "https://github.com/acme/api", info.RepositoryURL)
	assert.Equal(t, "secret", info.Environment["PRIVATE"])
}

func TestBootstrapSharesOneDeadlineAcrossDiscoveryEnrichmentAndApplication(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := servicestore.NewSQLStore(db)
	manager := swarm.NewMockServiceManager(ctrl)
	images := swarm.NewMockImageManager(ctrl)
	configs := swarm.NewMockConfigManager(ctrl)
	publisher := dispatcher.NewMockDispatcher(ctrl)
	listed := swarm.StackService{Name: "one", Image: "nginx:1", ServiceSpec: dockerswarm.ServiceSpec{
		TaskTemplate: dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Configs: []*dockerswarm.ConfigReference{
			{ConfigID: "config", File: &dockerswarm.ConfigReferenceFileTarget{Name: "/etc/nginx/default.conf"}},
		}}},
	}}
	second := listed
	second.Name = "two"
	var deadline time.Time
	started := time.Now()
	manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).DoAndReturn(
		func(ctx context.Context, _ swarm.ListServicesFilter) ([]swarm.StackService, error) {
			var ok bool
			deadline, ok = ctx.Deadline()
			assert.True(t, ok)
			assert.WithinDuration(t, started.Add(30*time.Second), deadline, time.Second)
			return []swarm.StackService{listed, second}, nil
		})
	checkDeadline := func(ctx context.Context) {
		actual, ok := ctx.Deadline()
		assert.True(t, ok)
		assert.Equal(t, deadline, actual, "all dependent operations share the original budget")
	}
	configs.EXPECT().Get(gomock.Any(), "config").DoAndReturn(func(ctx context.Context, _ string) (swarm.Config, error) {
		checkDeadline(ctx)
		return swarm.Config{}, assert.AnError
	}).Times(2)
	images.EXPECT().Get(gomock.Any(), "nginx:1").DoAndReturn(func(ctx context.Context, _ string) (swarm.Image, error) {
		checkDeadline(ctx)
		return swarm.Image{}, assert.AnError
	}).Times(2)
	publisher.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{}).DoAndReturn(
		func(ctx context.Context, _ events.Event) error {
			checkDeadline(ctx)
			all, readErr := store.List(ctx, domain.ListFilter{})
			require.NoError(t, readErr)
			assert.Len(t, all, 2)
			return nil
		})
	NewBootstrapper(application.NewCatalog(store, deploymentstore.NewStore(db), db, publisher, &swarm.Swarm{Services: manager, Images: images, Configs: configs}, enrichment.NewExtractor())).Run(t.Context())
}

func TestBootstrapCancellationDiscardsIncompleteSnapshot(t *testing.T) {
	for _, mode := range []string{"lifecycle", "deadline"} {
		for _, stage := range []string{"list", "config", "image", "application"} {
			t.Run(mode+"/"+stage, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				db, err := storage.OpenSQLite(t.Context(), t.TempDir())
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, db.Close()) })
				store := servicestore.NewSQLStore(db)
				old := []domain.Info{{Stack: "app", Name: "keep"}}
				_, err = store.ReplaceUnmanagedSnapshot(t.Context(), old)
				require.NoError(t, err)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if mode == "deadline" {
					var expire context.CancelFunc
					ctx, expire = context.WithTimeout(ctx, 100*time.Millisecond)
					defer expire()
				}
				stop := func(dependencyCtx context.Context) {
					if mode == "lifecycle" {
						cancel()
					}
					<-dependencyCtx.Done()
					if mode == "lifecycle" {
						assert.ErrorIs(t, dependencyCtx.Err(), context.Canceled)
					} else {
						assert.ErrorIs(t, dependencyCtx.Err(), context.DeadlineExceeded)
					}
				}
				manager := swarm.NewMockServiceManager(ctrl)
				images := swarm.NewMockImageManager(ctrl)
				configs := swarm.NewMockConfigManager(ctrl)
				publisher := dispatcher.NewMockDispatcher(ctrl)
				listed := swarm.StackService{Name: "new", Image: "nginx:1", ServiceSpec: dockerswarm.ServiceSpec{
					TaskTemplate: dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Configs: []*dockerswarm.ConfigReference{
						{ConfigID: "config", File: &dockerswarm.ConfigReferenceFileTarget{Name: "/etc/nginx/default.conf"}},
					}}},
				}}
				manager.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).DoAndReturn(
					func(callCtx context.Context, _ swarm.ListServicesFilter) ([]swarm.StackService, error) {
						if stage == "list" {
							stop(callCtx)
						}
						// Even if a dependency returns success after cancellation, no partial snapshot may be saved.
						return []swarm.StackService{listed}, nil
					})
				if stage != "list" {
					configs.EXPECT().Get(gomock.Any(), "config").DoAndReturn(func(callCtx context.Context, _ string) (swarm.Config, error) {
						if stage == "config" {
							stop(callCtx)
						}
						return swarm.Config{}, assert.AnError
					})
				}
				if stage == "image" || stage == "application" {
					images.EXPECT().Get(gomock.Any(), "nginx:1").DoAndReturn(func(callCtx context.Context, _ string) (swarm.Image, error) {
						if stage == "image" {
							stop(callCtx)
						}
						return swarm.Image{}, assert.AnError
					})
				}
				if stage == "application" {
					publisher.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{}).DoAndReturn(
						func(callCtx context.Context, _ events.Event) error { stop(callCtx); return callCtx.Err() })
				}
				NewBootstrapper(application.NewCatalog(store, deploymentstore.NewStore(db), db, publisher, &swarm.Swarm{Services: manager, Images: images, Configs: configs}, enrichment.NewExtractor())).Run(ctx)
				all, err := store.List(t.Context(), domain.ListFilter{})
				require.NoError(t, err)
				assert.Equal(t, old, all)
			})
		}
	}
}
