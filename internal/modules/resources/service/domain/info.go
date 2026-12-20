package domain

import (
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	webroute "github.com/swarm-deploy/webroute/api"
)

// Info is a persisted service metadata record.
type Info struct {
	// DockerID is the stable Docker service identifier.
	DockerID string `json:"docker_id"`
	// FullName is the full Docker service name, including any stack prefix.
	FullName string `json:"full_name"`
	// Managed reports whether GitOps owns the catalog entry.
	Managed bool `json:"managed"`

	// Metadata is resolved service metadata.
	Metadata `json:",inline"`

	// Name is a service name inside stack.
	Name string `json:"name"`
	// Stack is a docker stack name.
	Stack string `json:"stack"`
	// Image is a service container image reference.
	Image string `json:"image"`
	// Environment is a resolved container environment snapshot.
	Environment map[string]string `json:"environment,omitempty"`
	// Spec is a compact persisted service spec snapshot.
	Spec swarm.ServiceSpec `json:"spec"`
	// WebRoutes contains routes served by this service.
	WebRoutes []webroute.WebRoute `json:"web_routes,omitempty"`
	// ExportedRoutes contains nginx routes delivered by an ingress-gen job.
	ExportedRoutes []webroute.WebRoute `json:"exported_routes,omitempty"`
}

// GetName returns the service name.
func (i *Info) GetName() string {
	return i.Name
}

// PublicRouteAddresses lists frontend addresses without multiplying an nginx
// location by the number of servers in its upstream.
func PublicRouteAddresses(routes []webroute.WebRoute) []webroute.Address {
	addresses := make([]webroute.Address, 0, len(routes))
	seen := make(map[webroute.Address]bool)
	for _, route := range routes {
		if route.Provider == webroute.ProviderNameNginx {
			if route.From == (webroute.Address{}) || seen[route.From] {
				continue
			}
			seen[route.From] = true
		}
		addresses = append(addresses, route.From)
	}
	return addresses
}
