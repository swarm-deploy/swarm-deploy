package graph

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/knownapp"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	webroute "github.com/swarm-deploy/webroute/api"
)

func TestBuilderBuild(t *testing.T) {
	tests := []struct {
		name     string
		services []servicedomain.Info
		expected map[string]graphNodeSnapshot
	}{
		{
			name: "builds dependencies from supported env suffixes",
			services: []servicedomain.Info{
				{
					Stack: "prod",
					Name:  "api",
					WebRoutes: []webroute.WebRoute{
						{From: webroute.Address{Port: "443", Address: "api.example.com"}},
						{From: webroute.Address{Port: "8443", Address: "api.example.com/internal"}},
					},
					Environment: map[string]string{
						"DB_HOST":          "db",
						"REDIS_ADDR":       "redis:6379",
						"PAYMENTS_URL":     "http://payments:8080/v1/internal",
						"SEARCH_ADDRESS":   "search",
						"AUTH_ENDPOINT":    "https://auth/api",
						"IGNORED_VARIABLE": "worker",
					},
				},
				{Stack: "prod", Name: "db"},
				{Stack: "prod", Name: "redis"},
				{Stack: "prod", Name: "payments"},
				{Stack: "prod", Name: "search"},
				{Stack: "prod", Name: "auth"},
				{Stack: "prod", Name: "worker"},
			},
			expected: map[string]graphNodeSnapshot{
				"prod_api": {
					Endpoints: []string{"api.example.com:443", "api.example.com/internal:8443"},
					Depends:   []string{"prod_auth", "prod_db", "prod_payments", "prod_redis", "prod_search"},
				},
				"prod_auth":     {},
				"prod_db":       {},
				"prod_payments": {},
				"prod_redis":    {},
				"prod_search":   {},
				"prod_worker":   {},
			},
		},
		{
			name: "prefers same stack name and supports full service names",
			services: []servicedomain.Info{
				{
					Stack: "blue",
					Name:  "gateway",
					Environment: map[string]string{
						"API_HOST":    "api",
						"WORKER_ADDR": "green_worker:9000",
					},
				},
				{
					Stack: "blue",
					Name:  "api",
					WebRoutes: []webroute.WebRoute{
						{From: webroute.Address{Port: "443", Address: "blue-api.example.com"}},
					},
				},
				{Stack: "green", Name: "api"},
				{
					Stack: "green",
					Name:  "worker",
					WebRoutes: []webroute.WebRoute{
						{From: webroute.Address{Port: "8443", Address: "green-worker.example.com"}},
					},
				},
			},
			expected: map[string]graphNodeSnapshot{
				"blue_api": {
					Endpoints: []string{"blue-api.example.com:443"},
				},
				"blue_gateway": {
					Depends: []string{"blue_api", "green_worker"},
				},
				"green_api": {},
				"green_worker": {
					Endpoints: []string{"green-worker.example.com:8443"},
				},
			},
		},
		{
			name: "ignores self references unknown services and duplicate dependencies",
			services: []servicedomain.Info{
				{
					Stack: "prod",
					Name:  "api",
					Environment: map[string]string{
						"SELF_HOST":      "api",
						"SELF_URL":       "http://prod_api:8080",
						"CACHE_ADDR":     "redis:6379",
						"CACHE_ENDPOINT": "http://redis/health",
						"UNKNOWN_HOST":   "missing",
					},
				},
				{
					Stack: "prod",
					Name:  "redis",
					WebRoutes: []webroute.WebRoute{
						{From: webroute.Address{Port: "6379", Address: "redis-admin.example.com"}},
					},
				},
			},
			expected: map[string]graphNodeSnapshot{
				"prod_api": {
					Depends: []string{"prod_redis"},
				},
				"prod_redis": {
					Endpoints: []string{"redis-admin.example.com:6379"},
				},
			},
		},
		{
			name: "resolves dependencies from another stack by unique service name and dotted host",
			services: []servicedomain.Info{
				{
					Stack: "app",
					Name:  "api",
					Environment: map[string]string{
						"QDRANT_ADDR":   "qdrant:6333",
						"WORKER_URL":    "http://jobs.worker:8080/run",
						"SEARCH_HOST":   "tasks.search",
						"IGNORED_OTHER": "db",
					},
				},
				{Stack: "vector", Name: "qdrant"},
				{Stack: "jobs", Name: "worker"},
				{Stack: "search", Name: "search"},
				{Stack: "app", Name: "db"},
			},
			expected: map[string]graphNodeSnapshot{
				"app_api": {
					Depends: []string{"jobs_worker", "search_search", "vector_qdrant"},
				},
				"app_db":        {},
				"jobs_worker":   {},
				"search_search": {},
				"vector_qdrant": {},
			},
		},
		{
			name: "ignores ambiguous plain service names from another stack",
			services: []servicedomain.Info{
				{
					Stack: "app",
					Name:  "api",
					Environment: map[string]string{
						"CACHE_HOST": "redis",
					},
				},
				{Stack: "blue", Name: "redis"},
				{Stack: "green", Name: "redis"},
			},
			expected: map[string]graphNodeSnapshot{
				"app_api":     {},
				"blue_redis":  {},
				"green_redis": {},
			},
		},
		{
			name: "builds nginx proxy dependencies from nginx web route providers",
			services: []servicedomain.Info{
				{
					Stack:    "infra",
					Name:     "gateway",
					Metadata: servicedomain.Metadata{KnownApp: knownapp.NginxProxy},
				},
				{
					Stack: "prod",
					Name:  "api",
					WebRoutes: []webroute.WebRoute{
						{Provider: webroute.ProviderNameNginxProxy, From: webroute.Address{Port: "8080", Address: "api.example.com"}},
						{Provider: webroute.ProviderNameNginxProxy, From: webroute.Address{Port: "8081", Address: "api.example.com/internal"}},
					},
				},
				{
					Stack: "prod",
					Name:  "admin",
					WebRoutes: []webroute.WebRoute{
						{Provider: webroute.ProviderNameNginxProxy, From: webroute.Address{Port: "8080", Address: "admin.example.com"}},
					},
				},
				{
					Stack: "prod",
					Name:  "worker",
					WebRoutes: []webroute.WebRoute{
						{Provider: webroute.ProviderNameTraefik, From: webroute.Address{Port: "8080", Address: "worker.example.com"}},
					},
				},
				{
					Stack: "prod",
					Name:  "plain",
					WebRoutes: []webroute.WebRoute{
						{From: webroute.Address{Port: "8080", Address: "plain.example.com"}},
					},
				},
				{Stack: "prod", Name: "nginx-proxy"},
			},
			expected: map[string]graphNodeSnapshot{
				"infra_gateway": {
					Depends: []string{"prod_admin", "prod_api"},
				},
				"prod_admin": {
					Endpoints: []string{"admin.example.com:8080"},
				},
				"prod_api": {
					Endpoints: []string{"api.example.com:8080", "api.example.com/internal:8081"},
				},
				"prod_nginx-proxy": {},
				"prod_plain": {
					Endpoints: []string{"plain.example.com:8080"},
				},
				"prod_worker": {
					Endpoints: []string{"worker.example.com:8080"},
				},
			},
		},

		{
			name: "builds pomerium dependencies from route to and endpoint from route from",
			services: []servicedomain.Info{
				{
					Stack: "prod",
					Name:  "pomerium",
					WebRoutes: []webroute.WebRoute{
						{
							Provider: webroute.ProviderNamePomerium,
							From: webroute.Address{
								Domain:  "api.example.com",
								Address: "api.example.com",
							},
							To: &webroute.Address{
								Domain:  "api",
								Address: "api:8080",
								Port:    "8080",
							},
						},
						{
							Provider: webroute.ProviderNamePomerium,
							From: webroute.Address{
								Domain:  "admin.example.com",
								Address: "admin.example.com:8443",
								Port:    "8443",
							},
							To: &webroute.Address{
								Domain:  "admin",
								Address: "admin:9000",
								Port:    "9000",
							},
						},
					},
				},
				{Stack: "prod", Name: "api"},
				{Stack: "prod", Name: "admin"},
			},
			expected: map[string]graphNodeSnapshot{
				"prod_admin": {},
				"prod_api":   {},
				"prod_pomerium": {
					Endpoints: []string{"api.example.com", "admin.example.com:8443"},
					Depends:   []string{"prod_admin", "prod_api"},
				},
			},
		},
	}

	builder := NewBuilder()

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			built := builder.Build(testCase.services)

			assert.Equal(t, testCase.expected, graphDependenciesByNodeName(built))
		})
	}
}

type graphNodeSnapshot struct {
	Endpoints []string
	Depends   []string
}

func graphDependenciesByNodeName(graph Graph) map[string]graphNodeSnapshot {
	nodes := make(map[string]graphNodeSnapshot, len(graph.Nodes))
	for _, node := range graph.Nodes {
		nodes[node.Name] = graphNodeSnapshot{
			Endpoints: node.Endpoints,
			Depends:   node.Depends,
		}
	}

	return nodes
}

func TestTraefikDependenciesByNetwork(t *testing.T) {
	route := func(address string) webroute.WebRoute {
		return webroute.WebRoute{Provider: webroute.ProviderNameTraefik, From: webroute.Address{Address: address}}
	}
	public := swarm.ServiceNetwork{Target: "public-id", Aliases: []string{"gateway"}}
	private := swarm.ServiceNetwork{Target: "private-id", Aliases: []string{"gateway"}}
	monitoring := swarm.ServiceNetwork{Target: "monitoring-id"}
	services := []servicedomain.Info{
		{
			Stack: "edge", Name: "gateway", Image: "docker.io/library/traefik:v3",
			Spec:        swarm.ServiceSpec{Network: []swarm.ServiceNetwork{monitoring, public, {}}},
			WebRoutes:   []webroute.WebRoute{route("dashboard.example.org")},
			Environment: map[string]string{"METRICS_HOST": "metrics"},
		},
		{
			Stack: "edge", Name: "internal",
			Spec: swarm.ServiceSpec{Image: "traefik:v3", Network: []swarm.ServiceNetwork{private}},
		},
		{
			Stack: "shop", Name: "api",
			Spec:      swarm.ServiceSpec{Network: []swarm.ServiceNetwork{public, monitoring}},
			WebRoutes: []webroute.WebRoute{route("shop.example.org/api"), route("api.example.org")},
		},
		{
			Stack: "office", Name: "api",
			Spec:      swarm.ServiceSpec{Network: []swarm.ServiceNetwork{private}},
			WebRoutes: []webroute.WebRoute{route("office.example.org")},
		},
		{
			Name: "shared", Spec: swarm.ServiceSpec{Network: []swarm.ServiceNetwork{{Target: "private-id"}, {Target: "public-id"}}},
			WebRoutes: []webroute.WebRoute{route("shared.example.org")},
		},
		{
			Name: "traefik", Image: "traefik/whoami:latest",
			Spec:      swarm.ServiceSpec{Network: []swarm.ServiceNetwork{public}},
			WebRoutes: []webroute.WebRoute{{Provider: webroute.ProviderNameNginxProxy}},
		},
		{Name: "metrics"},
		{Name: "unknown", WebRoutes: []webroute.WebRoute{route("unknown.example.org")}},
		{
			Name: "empty", Spec: swarm.ServiceSpec{Network: []swarm.ServiceNetwork{{}}},
			WebRoutes: []webroute.WebRoute{route("empty.example.org")},
		},
	}

	nodes := graphDependenciesByNodeName(NewBuilder().Build(services))
	assert.Equal(t, []string{"metrics", "shared", "shop_api"}, nodes["edge_gateway"].Depends)
	assert.Equal(t, []string{"office_api", "shared"}, nodes["edge_internal"].Depends)
	assert.Empty(t, nodes["traefik"].Depends)
	assert.Empty(t, nodes["shop_api"].Depends)
	assert.Equal(t, []string{"shop.example.org/api", "api.example.org"}, nodes["shop_api"].Endpoints)
	assert.Equal(t, []string{"unknown.example.org"}, nodes["unknown"].Endpoints)
	assert.Equal(t, []string{"dashboard.example.org"}, nodes["edge_gateway"].Endpoints)
}

func TestExportedRoutesAreIsolatedByNamedVolume(t *testing.T) {
	for _, tc := range []struct {
		name          string
		secondVolume  string
		first, second []string
	}{
		{"independent proxies", "b", []string{"web_api"}, []string{"web_admin"}},
		{"ambiguous and missing volume", "a", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy := func(name, volume string) servicedomain.Info {
				return servicedomain.Info{Name: name, Image: "docker.io/library/nginx:alpine", Spec: swarm.ServiceSpec{NamedVolumes: []string{volume}}}
			}
			job := func(name, volume, host string) servicedomain.Info {
				return servicedomain.Info{Name: name, Spec: swarm.ServiceSpec{NamedVolumes: []string{volume}},
					ExportedRoutes: []webroute.WebRoute{{Provider: webroute.ProviderNameNginx, To: &webroute.Address{Domain: host}}}}
			}
			services := []servicedomain.Info{
				proxy("first", "a"), proxy("second", tc.secondVolume),
				job("export-a", "a", "web_api"), job("export-b", "b", "web_admin"),
				{Stack: "web", Name: "api"}, {Stack: "web", Name: "admin"},
			}
			nodes := graphDependenciesByNodeName(NewBuilder().Build(services))
			assert.Equal(t, tc.first, nodes["first"].Depends)
			assert.Equal(t, tc.second, nodes["second"].Depends)
			assert.Empty(t, nodes["export-a"].Depends)
			assert.Empty(t, nodes["export-b"].Depends)
			assert.Empty(t, services[0].WebRoutes)
			slices.Reverse(services)
			assert.Equal(t, nodes, graphDependenciesByNodeName(NewBuilder().Build(services)))
		})
	}
}

func TestNginxUsesExactServiceHosts(t *testing.T) {
	for _, tc := range []struct {
		host string
		want []string
	}{
		{"api.example.org", nil},
		{"api.example", nil},
		{"tasks.api.external.test", nil},
		{"app_api", []string{"app_api"}},
		{"tasks.app_api", []string{"app_api"}},
		{"api", []string{"app_api"}},
	} {
		t.Run(tc.host, func(t *testing.T) {
			services := []servicedomain.Info{
				{Stack: "app", Name: "api"},
				{Stack: "app", Name: "proxy", WebRoutes: []webroute.WebRoute{
					{Provider: webroute.ProviderNameNginx, To: &webroute.Address{Domain: tc.host}},
				}},
			}
			nodes := graphDependenciesByNodeName(NewBuilder().Build(services))
			assert.Equal(t, tc.want, nodes["app_proxy"].Depends)
		})
	}
}
