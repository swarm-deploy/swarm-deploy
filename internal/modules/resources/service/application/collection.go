package application

import (
	"context"
	"log/slog"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application/metadata/enrichment"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/utils"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm/consts"
	webroute "github.com/swarm-deploy/webroute/api"
)

// enrich builds the catalog record from one live observation and its source service.
// For deployment projection, service and desiredConfigs come from the sanitized desired snapshot;
// discovery supplies the listed name/image and no desired configs.
func (c *Catalog) enrich(ctx context.Context, status swarm.ServiceStatus,
	service compose.Service, desiredConfigs compose.Configs,
) domain.Info {
	info := domain.Info{
		DockerID: status.ID, FullName: status.FullName,
		Name: service.Name, Stack: status.Stack, Image: service.Image, Spec: status.Spec,
	}
	labels := enrichment.Labels{Service: status.Spec.Labels, Container: status.ContainerLabels}
	if len(status.ContainerEnv) > 0 {
		environment, err := compose.NewEnvironment(status.ContainerEnv)
		if err != nil {
			slog.WarnContext(ctx, "[service-catalog] service environment unavailable")
		} else {
			info.Environment = environment.Map
		}
	}
	configs := c.loadWebRouteConfigs(ctx, status.Stack, service, desiredConfigs, status.ContainerConfigs)
	if ctx.Err() != nil {
		return info
	}
	image, err := c.swarm.Images.Get(ctx, status.Spec.Image)
	if err != nil {
		slog.DebugContext(ctx, "[service-catalog] optional image metadata unavailable")
	} else {
		labels.Image = image.Labels
	}
	if ctx.Err() != nil {
		return info
	}
	info.Metadata = c.extractor.Extract(service.Image, labels)
	routes := c.routes.Resolve(ctx, info.Environment, configs, labels.Service)
	isJob := info.Spec.Mode == consts.ServiceModeReplicatedJob || info.Spec.Mode == consts.ServiceModeGlobalJob
	if !isJob || utils.ImageName(info.Image) != "ingress-gen" {
		info.WebRoutes = routes
		return info
	}

	// Exported config describes traffic served by nginx, never by the export job.
	for _, route := range routes {
		if route.Provider == webroute.ProviderNameNginx {
			info.ExportedRoutes = append(info.ExportedRoutes, route)
		} else {
			info.WebRoutes = append(info.WebRoutes, route)
		}
	}
	return info
}

func (c *Catalog) loadWebRouteConfigs(
	ctx context.Context,
	stackName string,
	service compose.Service,
	desiredConfigs compose.Configs,
	configs []swarm.ServiceConfig,
) []webroute.ServiceConfig {
	if len(configs) == 0 {
		return nil
	}

	out := make([]webroute.ServiceConfig, 0, len(configs))
	for i, cfg := range configs {
		if ctx.Err() != nil {
			return nil
		}
		desiredRef := matchDesiredConfigRef(service.Configs, cfg, i)
		var desiredConfig *compose.Config
		if desiredRef != nil {
			desiredConfig = desiredConfigs[desiredRef.Source]
		}

		routeConfig, ok := c.loadWebRouteConfig(ctx, stackName, service.Name, cfg, desiredConfig)
		if !ok {
			continue
		}

		out = append(out, routeConfig)
	}

	return out
}

func matchDesiredConfigRef(
	refs []compose.ObjectRef,
	live swarm.ServiceConfig,
	index int,
) *compose.ObjectRef {
	if live.Target != "" {
		for i := range refs {
			if refs[i].Target == live.Target {
				return &refs[i]
			}
		}
	}

	if index >= 0 && index < len(refs) {
		return &refs[index]
	}

	return nil
}

func (c *Catalog) loadWebRouteConfig(
	ctx context.Context,
	stackName string,
	serviceName string,
	ref swarm.ServiceConfig,
	desiredConfig *compose.Config,
) (webroute.ServiceConfig, bool) {
	if ref.Target == "" {
		return nil, false
	}

	if desiredConfig != nil && desiredConfig.Data != nil {
		return enrichment.NewWebRouteConfig(ref.Target, desiredConfig.Data), true
	}

	if len(ref.Data) > 0 {
		return enrichment.NewWebRouteConfig(ref.Target, ref.Data), true
	}

	configName := ref.ConfigName
	if configName == "" {
		configName = ref.ConfigID
	}
	if configName == "" {
		return nil, false
	}

	cfg, err := c.swarm.Configs.Get(ctx, configName)
	if err != nil {
		slog.InfoContext(ctx, "[service] failed to load service config for web route resolution",
			slog.String("stack", stackName),
			slog.String("service", serviceName),
			slog.String("config", configName),
			slog.Any("err", err),
		)

		return nil, false
	}
	if len(cfg.Data) == 0 {
		return nil, false
	}

	return enrichment.NewWebRouteConfig(ref.Target, cfg.Data), true
}
