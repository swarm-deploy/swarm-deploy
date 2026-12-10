package model

import (
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/enrichment/metadata"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	webroute "github.com/swarm-deploy/webroute/api"
)

// Info is a persisted service metadata record.
type Info struct {
	// DockerID is the stable Docker service identifier.
	DockerID string `json:"docker_id"`
	// FullName is the full Docker service name, including any stack prefix.
	FullName string `json:"full_name"`
	// Managed reports whether the GitOps managed label is true.
	Managed bool `json:"managed"`

	// Metadata is resolved service metadata.
	metadata.Metadata `json:",inline"`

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
	// WebRoutes is a list of public web routes resolved from service environment.
	WebRoutes []webroute.WebRoute `json:"web_routes,omitempty"`
}

// GetName returns the service name.
func (i *Info) GetName() string {
	return i.Name
}
