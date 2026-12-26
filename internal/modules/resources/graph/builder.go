package graph

import (
	"cmp"
	"net"
	"net/url"
	"slices"
	"sort"
	"strings"

	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	serviceType "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/stype"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/knownapp"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/utils"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	webroute "github.com/swarm-deploy/webroute/api"
)

var dependencyEnvSuffixes = []string{
	"_HOST",
	"_ADDR",
	"_URL",
	"_ADDRESS",
	"_ENDPOINT",
}

// Builder builds service dependency graphs from persisted service metadata.
type Builder struct{}

// NewBuilder creates a graph builder.
func NewBuilder() *Builder {
	return &Builder{}
}

// Build constructs a graph with direct service dependencies resolved from
// environment variables, web route upstreams and reverse proxy routes.
func (b *Builder) Build(services []servicedomain.Info) Graph {
	serviceByName := make(map[string][]servicedomain.Info, len(services))
	webRoutesByIndex := make(map[int][]webroute.WebRoute, len(services))

	for idx, svc := range services {
		nodeName := b.serviceNodeName(svc)
		serviceByName[svc.Name] = append(serviceByName[svc.Name], svc)
		if nodeName != svc.Name {
			serviceByName[nodeName] = append(serviceByName[nodeName], svc)
		}
		webRoutesByIndex[idx] = svc.WebRoutes
	}
	for _, job := range services {
		if len(job.ExportedRoutes) == 0 {
			continue
		}
		if idx, ok := nginxForExport(job.Spec.NamedVolumes, services); ok {
			webRoutesByIndex[idx] = slices.Concat(webRoutesByIndex[idx], job.ExportedRoutes)
		}
	}

	nodes := make([]Node, 0, len(services))
	for idx, svc := range services {
		webRoutes := webRoutesByIndex[idx]
		depends := b.mergeDependencies(
			b.resolveDependencies(svc, serviceByName),
			b.resolveWebRouteDependencies(svc, webRoutes, serviceByName),
		)
		depends = b.mergeDependencies(depends, b.resolveProxyDependencies(svc, services))

		nodes = append(nodes, Node{
			Name:      b.serviceNodeName(svc),
			Kind:      kindFromServiceType(svc.Type),
			Endpoints: b.resolveEndpoints(webRoutes),
			Depends:   depends,
		})
	}

	sort.Slice(nodes, func(i, j int) bool {
		return nodes[i].Name < nodes[j].Name
	})

	return Graph{Nodes: nodes}
}

// Only infer a proxy when the export job shares named volumes with one nginx service.
func nginxForExport(volumes []string, services []servicedomain.Info) (int, bool) {
	match := -1
	for idx, svc := range services {
		if len(svc.Spec.NamedVolumes) == 0 || utils.ImageName(svc.Image) != "nginx" {
			continue
		}
		for _, volume := range volumes {
			if !slices.Contains(svc.Spec.NamedVolumes, volume) {
				continue
			}
			if match >= 0 {
				return 0, false
			}
			match = idx
			break
		}
	}
	return match, match >= 0
}

func (b *Builder) resolveDependencies(
	source servicedomain.Info,
	serviceByName map[string][]servicedomain.Info,
) []string {
	if len(source.Environment) == 0 {
		return nil
	}

	dependencyNames := make(map[string]struct{})
	for envName, envValue := range source.Environment {
		if !b.isDependencyEnvName(envName) {
			continue
		}

		host := b.extractDependencyHost(envValue)
		if host == "" {
			continue
		}

		dependency, ok := b.resolveDependency(source, b.dependencyHostAliases(host), serviceByName)
		if !ok {
			continue
		}

		dependencyName := b.serviceNodeName(dependency)
		if dependencyName == b.serviceNodeName(source) {
			continue
		}

		dependencyNames[dependencyName] = struct{}{}
	}

	return b.sortedDependencyNames(dependencyNames)
}

func (b *Builder) resolveWebRouteDependencies(
	source servicedomain.Info,
	webRoutes []webroute.WebRoute,
	serviceByName map[string][]servicedomain.Info,
) []string {
	if len(webRoutes) == 0 {
		return nil
	}

	dependencyNames := make(map[string]struct{})
	for _, route := range webRoutes {
		if route.To == nil {
			continue
		}

		host := b.extractDependencyHost(route.To.Address)
		if host == "" {
			host = route.To.Domain
		}
		if host == "" {
			continue
		}

		// An external nginx upstream such as api.example.org must not
		// become a dependency on a service named api.
		var aliases []string
		if route.Provider == webroute.ProviderNameNginx {
			aliases = []string{host, strings.TrimPrefix(host, "tasks.")}
		} else {
			aliases = b.dependencyHostAliases(host)
		}
		dependency, ok := b.resolveDependency(source, aliases, serviceByName)
		if !ok {
			continue
		}

		dependencyName := b.serviceNodeName(dependency)
		if dependencyName == b.serviceNodeName(source) {
			continue
		}

		dependencyNames[dependencyName] = struct{}{}
	}

	return b.sortedDependencyNames(dependencyNames)
}

func (b *Builder) resolveProxyDependencies(source servicedomain.Info, services []servicedomain.Info) []string {
	var provider webroute.ProviderName
	switch {
	case source.KnownApp == knownapp.NginxProxy:
		provider = webroute.ProviderNameNginxProxy
	case utils.ImageName(cmp.Or(source.Spec.Image, source.Image)) == "traefik":
		provider = webroute.ProviderNameTraefik
	default:
		return nil
	}

	dependencyNames := make(map[string]struct{})
	sourceName := b.serviceNodeName(source)

	for _, svc := range services {
		if !b.hasWebRouteProvider(svc.WebRoutes, provider) {
			continue
		}
		if provider == webroute.ProviderNameTraefik && !shareNetwork(source.Spec.Network, svc.Spec.Network) {
			continue
		}
		dependencyName := b.serviceNodeName(svc)
		if dependencyName == sourceName {
			continue
		}

		dependencyNames[dependencyName] = struct{}{}
	}

	return b.sortedDependencyNames(dependencyNames)
}

func (b *Builder) hasWebRouteProvider(routes []webroute.WebRoute, provider webroute.ProviderName) bool {
	for _, route := range routes {
		if route.Provider == provider {
			return true
		}
	}

	return false
}

func shareNetwork(left, right []swarm.ServiceNetwork) bool {
	for _, a := range left {
		if strings.TrimSpace(a.Target) == "" {
			continue
		}
		for _, b := range right {
			if a.Target == b.Target {
				return true
			}
		}
	}
	return false
}

func (b *Builder) mergeDependencies(left []string, right []string) []string {
	if len(left) == 0 {
		return right
	}
	if len(right) == 0 {
		return left
	}

	dependencyNames := make(map[string]struct{}, len(left)+len(right))
	for _, dependencyName := range left {
		dependencyNames[dependencyName] = struct{}{}
	}
	for _, dependencyName := range right {
		dependencyNames[dependencyName] = struct{}{}
	}

	return b.sortedDependencyNames(dependencyNames)
}

func (b *Builder) sortedDependencyNames(dependencyNames map[string]struct{}) []string {
	if len(dependencyNames) == 0 {
		return nil
	}

	dependencies := make([]string, 0, len(dependencyNames))
	for dependencyName := range dependencyNames {
		dependencies = append(dependencies, dependencyName)
	}

	sort.Slice(dependencies, func(i, j int) bool {
		return dependencies[i] < dependencies[j]
	})

	return dependencies
}

func (b *Builder) resolveEndpoints(webRoutes []webroute.WebRoute) []string {
	if len(webRoutes) == 0 {
		return nil
	}

	endpoints := make([]string, 0, len(webRoutes))
	for _, address := range servicedomain.PublicRouteAddresses(webRoutes) {
		endpoint := formatWebRouteEndpoint(address)
		if endpoint == "" {
			continue
		}

		endpoints = append(endpoints, endpoint)
	}

	if len(endpoints) == 0 {
		return nil
	}

	return endpoints
}

func formatWebRouteEndpoint(address webroute.Address) string {
	endpoint := strings.TrimSpace(address.Address)
	if endpoint == "" {
		endpoint = strings.TrimSpace(address.Domain)
	}
	if endpoint == "" {
		return ""
	}

	port := strings.TrimSpace(address.Port)
	if port == "" || addressHasPort(endpoint) {
		return endpoint
	}

	return endpoint + ":" + port
}

func addressHasPort(address string) bool {
	host := address
	if idx := strings.IndexAny(host, "/?"); idx >= 0 {
		host = host[:idx]
	}

	return strings.Contains(host, ":")
}

func (b *Builder) isDependencyEnvName(name string) bool {
	upperName := strings.ToUpper(name)
	for _, suffix := range dependencyEnvSuffixes {
		if strings.HasSuffix(upperName, suffix) {
			return true
		}
	}

	return false
}

func (b *Builder) extractDependencyHost(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}

	if parsedURL, err := url.Parse(value); err == nil && parsedURL.Host != "" {
		return parsedURL.Hostname()
	}

	if parsedURL, err := url.Parse("//" + value); err == nil && parsedURL.Host != "" {
		return parsedURL.Hostname()
	}

	trimmed := b.trimAddressDecorators(value)
	if trimmed == "" {
		return ""
	}

	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		return host
	}

	return trimmed
}

func (b *Builder) trimAddressDecorators(value string) string {
	trimmed := value
	if idx := strings.Index(trimmed, "@"); idx >= 0 {
		trimmed = trimmed[idx+1:]
	}
	if idx := strings.IndexAny(trimmed, "/?"); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	if idx := strings.Index(trimmed, ":"); idx >= 0 && strings.Count(trimmed, ":") == 1 {
		trimmed = trimmed[:idx]
	}

	return strings.TrimSpace(trimmed)
}

func (b *Builder) resolveDependency(
	source servicedomain.Info,
	aliases []string,
	serviceByName map[string][]servicedomain.Info,
) (servicedomain.Info, bool) {
	for _, candidate := range aliases {
		if dependency, ok := b.findServiceInStack(serviceByName[candidate], source.Stack); ok {
			return dependency, true
		}
	}

	for _, candidate := range aliases {
		dependencies := serviceByName[candidate]
		if len(dependencies) == 1 {
			return dependencies[0], true
		}
	}

	return servicedomain.Info{}, false
}

func (b *Builder) findServiceInStack(services []servicedomain.Info, stackName string) (servicedomain.Info, bool) {
	for _, svc := range services {
		if svc.Stack == stackName {
			return svc, true
		}
	}

	return servicedomain.Info{}, false
}

func (b *Builder) dependencyHostAliases(host string) []string {
	trimmedHost := strings.TrimSpace(host)
	if trimmedHost == "" {
		return nil
	}

	aliases := make([]string, 0)
	seen := map[string]struct{}{}
	add := func(alias string) {
		alias = strings.TrimSpace(alias)
		if alias == "" {
			return
		}
		if _, exists := seen[alias]; exists {
			return
		}

		seen[alias] = struct{}{}
		aliases = append(aliases, alias)
	}

	add(trimmedHost)

	withoutTasksPrefix := strings.TrimPrefix(trimmedHost, "tasks.")
	add(withoutTasksPrefix)

	parts := strings.Split(withoutTasksPrefix, ".")
	if len(parts) >= 2 { //nolint:mnd // nn
		add(b.stackServiceKey(parts[1], parts[0]))
		add(b.stackServiceKey(parts[0], parts[1]))
		add(parts[0])
	}

	return aliases
}

func (b *Builder) serviceNodeName(svc servicedomain.Info) string {
	if svc.Stack == "" {
		return svc.Name
	}

	return b.stackServiceKey(svc.Stack, svc.Name)
}

func (b *Builder) stackServiceKey(stackName string, serviceName string) string {
	if stackName == "" {
		return serviceName
	}

	return stackName + "_" + serviceName
}

func kindFromServiceType(typ serviceType.Type) Kind {
	switch typ {
	case serviceType.Application:
		return KindApplication
	case serviceType.Monitoring:
		return KindMonitoring
	case serviceType.Delivery:
		return KindDelivery
	case serviceType.ReverseProxy:
		return KindReverseProxy
	case serviceType.DeploymentManagementSystem:
		return KindDeploymentManagementSystem
	case serviceType.Database:
		return KindDatabase
	case serviceType.SecretManager:
		return KindSecretManager
	case serviceType.CronManager:
		return KindCronManager
	case serviceType.MCP:
		return KindMCP
	default:
		return KindApplication
	}
}
