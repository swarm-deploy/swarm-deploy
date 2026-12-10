package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/enrichment"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/enrichment/metadata"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	webroute "github.com/swarm-deploy/webroute/api"
)

const bootstrapTimeout = 30 * time.Second

// Bootstrapper discovers the external service catalog once alongside workers and HTTP.
type Bootstrapper struct {
	catalog   *application.Catalog
	swarm     *swarm.Swarm
	extractor *metadata.Extractor
	routes    *enrichment.WebRouteResolver
}

// NewBootstrapper creates a one-shot service catalog importer.
func NewBootstrapper(catalog *application.Catalog, managers *swarm.Swarm, extractor *metadata.Extractor) *Bootstrapper {
	return &Bootstrapper{catalog: catalog, swarm: managers, extractor: extractor,
		routes: enrichment.NewWebRouteResolver()}
}

// Run attempts one complete discovery and import within a single lifecycle-bound deadline.
func (b *Bootstrapper) Run(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, bootstrapTimeout)
	defer cancel()
	defer func() {
		if err := ctx.Err(); err != nil {
			slog.WarnContext(ctx, "[service-bootstrap] discovery cancelled; incomplete snapshot discarded",
				slog.Any("reason", err), slog.Duration("budget", bootstrapTimeout))
		}
	}()
	if ctx.Err() != nil {
		return
	}
	services, err := b.swarm.Services.ListServices(ctx, swarm.ListServicesFilter{})
	if err != nil {
		// Docker errors may contain credentials or container data; do not log their text.
		slog.WarnContext(ctx, "[service-bootstrap] Docker service list unavailable; retaining catalog")
		return
	}
	snapshot := make([]model.Info, 0, len(services))
	for _, service := range services {
		if ctx.Err() != nil {
			return
		}
		if _, initJob := service.Labels[labelsdict.InitJobName]; initJob {
			continue
		}
		snapshot = append(snapshot, b.enrich(ctx, service))
	}
	if ctx.Err() != nil {
		return
	}
	err = b.catalog.ReplaceUnmanagedSnapshot(ctx, snapshot)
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
	if ctx.Err() != nil {
		return info
	}
	image, err := b.swarm.Images.Get(ctx, service.Image)
	if err != nil {
		slog.DebugContext(ctx, "[service-bootstrap] optional image metadata unavailable")
	} else {
		labels.Image = image.Labels
	}
	if ctx.Err() != nil {
		return info
	}
	info.Metadata = b.extractor.Extract(info.Image, labels)
	info.WebRoutes = b.routes.Resolve(ctx, info.Environment, configs)
	return info
}

func (b *Bootstrapper) loadConfigs(ctx context.Context, refs []swarm.ServiceConfig) []webroute.ServiceConfig {
	configs := make([]webroute.ServiceConfig, 0, len(refs))
	for _, ref := range refs {
		if ctx.Err() != nil {
			return nil
		}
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
