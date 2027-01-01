package application

import (
	"context"
	"testing"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application/metadata/enrichment"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	webroute "github.com/swarm-deploy/webroute/api"
	"go.uber.org/mock/gomock"
)

func TestCatalogCollectsDiscoveryAndDeploymentMetadata(t *testing.T) {
	for _, source := range []string{"discovery", "deployment"} {
		t.Run(source, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db, err := storage.OpenSQLite(t.Context(), t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			store := servicestore.NewSQLStore(db)
			deployments := deploymentstore.NewStore(db)
			services := swarm.NewMockServiceManager(ctrl)
			images := swarm.NewMockImageManager(ctrl)
			configs := swarm.NewMockConfigManager(ctrl)
			bus := dispatcher.NewMockDispatcher(ctrl)
			writeStarted := false
			transactionDB := storage.NewMockDatabase(ctrl)
			transactionDB.EXPECT().WithinTransaction(gomock.Any(), gomock.Any()).DoAndReturn(
				func(ctx context.Context, apply func(context.Context) error) error {
					writeStarted = true
					return db.WithinTransaction(ctx, apply)
				})
			catalog := NewCatalog(store, deployments, transactionDB, bus,
				&swarm.Swarm{Services: services, Images: images, Configs: configs}, enrichment.NewExtractor())
			labels := map[string]string{
				labelsdict.ServiceDescription:                        "Gateway",
				labelsdict.ServiceManagedLabelKey:                    "true",
				"traefik.http.routers.app.rule":                      "Host(`app.example.com`) && PathPrefix(`/api`)",
				"traefik.http.services.app.loadbalancer.server.port": "8080",
			}
			container := &dockerswarm.ContainerSpec{Image: "pomerium/pomerium:live", Env: []string{"PRIVATE=value"},
				Labels: map[string]string{
					labelsdict.ServiceType:              "reverseProxy",
					"traefik.http.routers.ignored.rule": "Host(`container.example.com`)",
				},
				Configs: []*dockerswarm.ConfigReference{{ConfigID: "config-id",
					File: &dockerswarm.ConfigReferenceFileTarget{Name: "/etc/pomerium/config.yaml"}}}}
			spec := dockerswarm.ServiceSpec{Annotations: dockerswarm.Annotations{Name: "app_gateway", Labels: labels},
				TaskTemplate: dockerswarm.TaskSpec{ContainerSpec: container}}
			images.EXPECT().Get(gomock.Any(), container.Image).DoAndReturn(func(context.Context, string) (swarm.Image, error) {
				assert.False(t, writeStarted, "image inspection must precede the write transaction")
				return swarm.Image{Labels: map[string]string{"org.opencontainers.image.source": "https://github.com/acme/gateway"}}, nil
			})
			configs.EXPECT().Get(gomock.Any(), "config-id").DoAndReturn(func(context.Context, string) (swarm.Config, error) {
				assert.False(t, writeStarted, "config inspection must precede the write transaction")
				return swarm.Config{Data: []byte("routes:\n  - from: https://gateway.example.com\n    to: http://api:8080\n")}, nil
			})
			expectedImage := container.Image
			if source == "discovery" {
				services.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return([]swarm.StackService{{
					ID: "docker-id", Name: "gateway", Stack: "app", FullName: spec.Name,
					Image: container.Image, Labels: labels, ServiceSpec: spec,
				}}, nil)
				bus.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{}).Return(nil)
				err = catalog.ReplaceUnmanagedSnapshot(t.Context())
			} else {
				expectedImage = "pomerium/pomerium:desired"
				desired := compose.File{Compose: compose.Compose{Services: []compose.Service{{Name: "gateway", Image: expectedImage}}}}
				id := saveSuccessfulDeployment(t, db, "app", desired)
				services.EXPECT().GetStatus(gomock.Any(), swarm.NewServiceReference("app", "gateway")).Return(swarm.ServiceStatus{
					ID: "docker-id", FullName: spec.Name, Spec: swarm.ProjectServiceSpec(spec),
					ContainerLabels: container.Labels, ContainerEnv: container.Env,
					ContainerConfigs: swarm.ProjectServiceSpec(spec).Configs,
				}, nil)
				bus.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{StackName: "app"}).Return(nil)
				err = catalog.ApplyDeployment(t.Context(), "source", &events.DeploySuccess{DeployEvent: events.DeployEvent{
					DeploymentID: id, StackName: "app",
				}})
			}
			require.NoError(t, err)
			info, err := store.Find(t.Context(), servicedomain.Filter{Stacks: []string{"app"}, Name: "gateway"})
			require.NoError(t, err)
			require.NotNil(t, info)
			assert.Equal(t, "docker-id", info.DockerID)
			assert.Equal(t, "app_gateway", info.FullName)
			assert.Equal(t, source == "deployment", info.Managed)
			assert.Equal(t, expectedImage, info.Image)
			assert.Equal(t, container.Image, info.Spec.Image)
			assert.Equal(t, "Gateway", info.Description)
			assert.Equal(t, "https://github.com/acme/gateway", info.RepositoryURL)
			assert.Equal(t, "value", info.Environment["PRIVATE"])
			assert.ElementsMatch(t, []webroute.WebRoute{
				{
					Provider: webroute.ProviderNamePomerium,
					From:     webroute.Address{Domain: "gateway.example.com", Address: "gateway.example.com"},
					To:       &webroute.Address{Domain: "api", Address: "api:8080", Port: "8080"},
				},
				{
					Provider: webroute.ProviderNameTraefik,
					From:     webroute.Address{Domain: "app.example.com", Address: "app.example.com/api"},
				},
			}, info.WebRoutes)
		})
	}
}

func TestCatalogResolvesIngressGenFromServiceLabels(t *testing.T) {
	labels := map[string]string{
		"http.port":               "8000",
		"http.routes.web.url":     "https://api.example.org/web/",
		"http.routes.web.rewrite": "/",
	}
	for _, tc := range []struct {
		name   string
		labels enrichment.Labels
		want   []webroute.WebRoute
	}{
		{
			name:   "service labels without environment or configs",
			labels: enrichment.Labels{Service: labels},
			want: []webroute.WebRoute{{
				Provider: webroute.ProviderNameIngressGen,
				From:     webroute.Address{Domain: "api.example.org", Address: "api.example.org/web/", Port: "8000"},
			}},
		},
		{name: "ignore container and image labels", labels: enrichment.Labels{Container: labels, Image: labels}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			images := swarm.NewMockImageManager(ctrl)
			images.EXPECT().Get(gomock.Any(), "gateway:1").Return(swarm.Image{Labels: tc.labels.Image}, nil)
			db := storage.NewMockDatabase(ctrl)
			catalog := NewCatalog(servicestore.NewSQLStore(db), deploymentstore.NewStore(db), db,
				dispatcher.NewMockDispatcher(ctrl), &swarm.Swarm{Images: images}, enrichment.NewExtractor())
			info := catalog.enrich(t.Context(), swarm.ServiceStatus{
				Spec:            swarm.ServiceSpec{Image: "gateway:1", Labels: tc.labels.Service},
				ContainerLabels: tc.labels.Container,
			}, compose.Service{Name: "gateway", Image: "gateway:1"}, nil)
			assert.Equal(t, tc.want, info.WebRoutes)
		})
	}
}

func TestCatalogPreservesConfigPayloadPrecedence(t *testing.T) {
	for _, source := range []string{"desired", "live", "docker"} {
		t.Run(source, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			configs := swarm.NewMockConfigManager(ctrl)
			images := swarm.NewMockImageManager(ctrl)
			catalog := NewCatalog(servicestore.NewSQLStore(storage.NewMockDatabase(ctrl)),
				deploymentstore.NewStore(storage.NewMockDatabase(ctrl)), storage.NewMockDatabase(ctrl),
				dispatcher.NewMockDispatcher(ctrl), &swarm.Swarm{Configs: configs, Images: images}, enrichment.NewExtractor())
			payload := func(domain string) []byte {
				return []byte("routes:\n  - from: https://" + domain + ".example.com\n    to: http://api:8080\n")
			}
			ref := swarm.ServiceConfig{ConfigID: "config-id", Target: "/etc/pomerium/config.yaml"}
			desiredConfigs := compose.Configs{"routes": {Data: payload("desired")}}
			ref.Data = payload("live")
			if source != "desired" {
				desiredConfigs["routes"].Data = nil
			}
			if source == "docker" {
				ref.Data = nil
				configs.EXPECT().Get(gomock.Any(), "config-id").Return(swarm.Config{Data: payload("docker")}, nil)
			}
			images.EXPECT().Get(gomock.Any(), "pomerium/pomerium:1").Return(swarm.Image{}, swarm.ErrImageNotFound)
			info := catalog.enrich(t.Context(), swarm.ServiceStatus{
				Stack: "app", Spec: swarm.ServiceSpec{Image: "pomerium/pomerium:1"}, ContainerConfigs: []swarm.ServiceConfig{ref},
			}, compose.Service{Name: "gateway", Image: "pomerium/pomerium:1",
				Configs: []compose.ObjectRef{{Source: "routes", Target: ref.Target}}}, desiredConfigs)
			require.Len(t, info.WebRoutes, 1)
			assert.Equal(t, source+".example.com", info.WebRoutes[0].From.Domain)
		})
	}
}
