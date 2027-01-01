package domain

import "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/stype"

// Filter combines exact catalog criteria. An empty filter lists the full catalog.
type Filter struct {
	// Stacks match any listed stack, including "" for unstacked services.
	Stacks []string
	// Name is the service name without its stack prefix.
	Name string
	// DockerID is the exact Docker service identifier.
	DockerID string
	// Type selects services by their catalog classification.
	Type stype.Type
}
