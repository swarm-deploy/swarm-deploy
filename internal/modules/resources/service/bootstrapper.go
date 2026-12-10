package service

import (
	"context"
	"log/slog"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/enrichment"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/enrichment/metadata"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	webroute "github.com/swarm-deploy/webroute/api"
)

// Bootstrapper imports the initial Docker service catalog before workers and traffic start.
type Bootstrapper struct {
	store     modelstore.Store
	swarm     *swarm.Swarm
	extractor *metadata.Extractor
	routes    *enrichment.WebRouteResolver
	db        storage.Database
	publisher dispatcher.Dispatcher
}

// NewBootstrapper creates a one-shot service catalog importer.
func NewBootstrapper(store modelstore.Store, managers *swarm.Swarm, extractor *metadata.Extractor,
	db storage.Database, publisher dispatcher.Dispatcher,
) *Bootstrapper {
	return &Bootstrapper{store: store, swarm: managers, extractor: extractor,
		routes: enrichment.NewWebRouteResolver(), db: db, publisher: publisher}
}

// Run attempts one complete import. Failure preserves the previous catalog and permits startup.
func (b *Bootstrapper) Run(ctx context.Context) {
	services, err := b.swarm.Services.ListServices(ctx, swarm.ListServicesFilter{})
	if err != nil {
		// Docker errors may contain credentials or container data; do not log their text.
		slog.WarnContext(ctx, "[service-bootstrap] Docker service list unavailable; retaining catalog")
		return
	}
	snapshot := make([]model.Info, 0, len(services))
	for _, service := range services {
		if _, initJob := service.Labels[labelsdict.InitJobName]; initJob {
			continue
		}
		snapshot = append(snapshot, b.enrich(ctx, service))
	}
	err = b.db.WithinTransaction(ctx, func(ctx context.Context) error {
		changed, replaceErr := b.store.ReplaceSnapshot(ctx, snapshot)
		if replaceErr != nil {
			return replaceErr
		}
		if !changed {
			return nil
		}
		return b.publisher.Publish(ctx, &events.ServiceCatalogUpdated{})
	})
	if err != nil {
		slog.WarnContext(ctx, "[service-bootstrap] catalog import failed; retaining catalog")
	}
}

func (b *Bootstrapper) enrich(ctx context.Context, service swarm.StackService) model.Info {
	spec := swarm.ProjectServiceSpec(service.ServiceSpec)
	labels := metadata.Labels{Service: service.Labels}
	info := model.Info{DockerID: service.ID, FullName: service.FullName,
		Managed: labelsdict.ServiceManaged(service.Labels), Name: service.Name, Stack: service.Stack,
		Image: service.Image, Spec: spec}
	var configs []webroute.ServiceConfig
	if container := service.ServiceSpec.TaskTemplate.ContainerSpec; container != nil {
		labels.Container = container.Labels
		environment, err := compose.NewEnvironment(container.Env)
		if err != nil {
			slog.WarnContext(ctx, "[service-bootstrap] service environment unavailable")
		} else {
			info.Environment = environment.Map
		}
		configs = b.loadConfigs(ctx, spec.Configs)
	}
	image, err := b.swarm.Images.Get(ctx, service.Image)
	if err != nil {
		slog.DebugContext(ctx, "[service-bootstrap] optional image metadata unavailable")
	} else {
		labels.Image = image.Labels
	}
	info.Metadata = b.extractor.Extract(info.Image, labels)
	info.WebRoutes = b.routes.Resolve(ctx, info.Environment, configs)
	return info
}

func (b *Bootstrapper) loadConfigs(ctx context.Context, refs []swarm.ServiceConfig) []webroute.ServiceConfig {
	configs := make([]webroute.ServiceConfig, 0, len(refs))
	for _, ref := range refs {
		if ref.Target == "" {
			continue
		}
		name := ref.ConfigID
		if name == "" {
			name = ref.ConfigName
		}
		if name == "" {
			continue
		}
		cfg, err := b.swarm.Configs.Get(ctx, name)
		if err != nil {
			slog.DebugContext(ctx, "[service-bootstrap] optional route config unavailable")
			continue
		}
		configs = append(configs, enrichment.NewWebRouteConfig(ref.Target, cfg.Data))
	}
	return configs
}
