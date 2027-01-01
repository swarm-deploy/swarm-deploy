package application

import (
	"slices"
	"testing"

	"github.com/docker/docker/api/types/mount"
	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/graph"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application/metadata/enrichment"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestNginxGraphFromCatalog(t *testing.T) {
	for _, tc := range []struct {
		name string
		job  dockerswarm.ServiceMode
	}{
		{"replicated export", dockerswarm.ServiceMode{ReplicatedJob: &dockerswarm.ReplicatedJob{}}},
		{"global export", dockerswarm.ServiceMode{GlobalJob: &dockerswarm.GlobalJob{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db, err := storage.OpenSQLite(t.Context(), t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			store := servicestore.NewSQLStore(db)
			services := swarm.NewMockServiceManager(ctrl)
			configs := swarm.NewMockConfigManager(ctrl)
			images := swarm.NewMockImageManager(ctrl)
			bus := dispatcher.NewMockDispatcher(ctrl)
			catalog := NewCatalog(store, deploymentstore.NewStore(db), db, bus,
				&swarm.Swarm{Services: services, Configs: configs, Images: images}, enrichment.NewExtractor())

			mounts := []mount.Mount{
				{Type: mount.TypeVolume, Source: "edge_runtime"},
				{Type: mount.TypeVolume, Source: "edge_control"},
				{Type: mount.TypeBind, Source: "/data"},
				{Type: mount.TypeVolume},
			}
			proxy := nginxService("proxy", "nginx:alpine", "/etc/nginx/nginx.conf", mounts)
			export := nginxService("export", "registry.test/tools/ingress-gen:1", "/input/nginx.generated.conf", mounts)
			export.ServiceSpec.Mode = tc.job
			files := nginxService("files", "nginx:alpine", "", mounts[2:])
			services.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return([]swarm.StackService{
				export, proxy, files, {Stack: "app", Name: "api", Image: "api:1"}, {Stack: "app", Name: "other", Image: "other:1"},
			}, nil)
			images.EXPECT().Get(gomock.Any(), gomock.Any()).Return(swarm.Image{}, nil).Times(5)
			configs.EXPECT().Get(gomock.Any(), "proxy").Return(swarm.Config{Data: []byte(`http {
  include /runtime/current/*.conf;
  server {server_name static.test; location / {proxy_pass http://files:80;}}
 }`)}, nil)
			configs.EXPECT().Get(gomock.Any(), "export").Return(swarm.Config{Data: []byte(`
  upstream pool {zone pool 64k; server app_api:80 resolve; server app_other:81 backup;}
  server {server_name api.test; location /web/ {proxy_pass http://pool/;}}
 `)}, nil)
			bus.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{}).Return(nil)
			require.NoError(t, catalog.ReplaceUnmanagedSnapshot(t.Context()))
			all, err := store.List(t.Context(), servicedomain.ListFilter{})
			require.NoError(t, err)
			require.Len(t, all, 5)
			for _, svc := range all {
				if svc.Name == "export" {
					assert.Empty(t, svc.WebRoutes)
					assert.Len(t, svc.ExportedRoutes, 2)
					assert.Equal(t, []string{"edge_runtime", "edge_control"}, svc.Spec.NamedVolumes)
				}
			}
			nodes := graph.NewBuilder().Build(all).Nodes
			require.Len(t, nodes, 5)
			var foundProxy bool
			for _, node := range nodes {
				if node.Name == "edge_proxy" {
					foundProxy = true
					assert.Equal(t, graph.KindReverseProxy, node.Kind)
					assert.Equal(t, []string{"app_api", "app_other", "edge_files"}, node.Depends)
					assert.Equal(t, []string{"static.test/", "api.test/web/"}, node.Endpoints)
				} else {
					assert.Empty(t, node.Depends)
					assert.Empty(t, node.Endpoints)
				}
			}
			assert.True(t, foundProxy)
		})
	}
}

func nginxService(name, image, target string, mounts []mount.Mount) swarm.StackService {
	container := &dockerswarm.ContainerSpec{Image: image, Mounts: mounts}
	if target != "" {
		container.Configs = []*dockerswarm.ConfigReference{{
			ConfigName: name, File: &dockerswarm.ConfigReferenceFileTarget{Name: target},
		}}
	}
	return swarm.StackService{Name: name, Stack: "edge", Image: image, ServiceSpec: dockerswarm.ServiceSpec{
		TaskTemplate: dockerswarm.TaskSpec{ContainerSpec: container},
	}}
}

func TestNginxManagedCatalogRefresh(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := servicestore.NewSQLStore(db)
	services := swarm.NewMockServiceManager(ctrl)
	configs := swarm.NewMockConfigManager(ctrl)
	images := swarm.NewMockImageManager(ctrl)
	bus := dispatcher.NewMockDispatcher(ctrl)
	catalog := NewCatalog(store, deploymentstore.NewStore(db), db, bus,
		&swarm.Swarm{Services: services, Configs: configs, Images: images}, enrichment.NewExtractor())

	mounts := []mount.Mount{{Type: mount.TypeVolume, Source: "runtime"}}
	export := nginxService("export", "ingress-gen:1", "/input/nginx.generated.conf", mounts)
	export.ServiceSpec.Mode.ReplicatedJob = &dockerswarm.ReplicatedJob{}
	live := []swarm.StackService{
		export, nginxService("proxy", "nginx:alpine", "", mounts),
		nginxService("api", "api:1", "", nil),
	}
	var desired compose.File
	for _, svc := range live {
		desired.Compose.Services = append(desired.Compose.Services, compose.Service{Name: svc.Name, Image: svc.Image})
		spec := swarm.ProjectServiceSpec(svc.ServiceSpec)
		services.EXPECT().GetStatus(gomock.Any(), swarm.NewServiceReference("edge", svc.Name)).
			Return(swarm.ServiceStatus{Spec: spec, ContainerConfigs: spec.Configs}, nil)
	}
	images.EXPECT().Get(gomock.Any(), gomock.Any()).Return(swarm.Image{}, nil).Times(len(live))
	configs.EXPECT().Get(gomock.Any(), "export").Return(swarm.Config{Data: []byte(
		"server { server_name edge.test; location / { proxy_pass http://api; } }",
	)}, nil)
	bus.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{StackName: "edge"}).Return(nil)
	id := saveSuccessfulDeployment(t, db, "edge", desired)
	require.NoError(t, catalog.ApplyDeployment(t.Context(), "source", &events.DeploySuccess{
		DeployEvent: events.DeployEvent{DeploymentID: id, StackName: "edge"},
	}))

	all, err := store.List(t.Context(), servicedomain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, all, len(live))
	nodes := graph.NewBuilder().Build(all).Nodes
	require.Len(t, nodes, len(live))
	assert.Equal(t, "edge_export", nodes[1].Name)
	assert.Empty(t, nodes[1].Depends)
	assert.Empty(t, nodes[1].Endpoints)
	assert.Equal(t, "edge_proxy", nodes[2].Name)
	assert.Equal(t, []string{"edge_api"}, nodes[2].Depends)
	assert.Equal(t, []string{"edge.test/"}, nodes[2].Endpoints)
	again, err := store.List(t.Context(), servicedomain.ListFilter{})
	require.NoError(t, err)
	slices.Reverse(again)
	assert.Equal(t, nodes, graph.NewBuilder().Build(again).Nodes)
}
