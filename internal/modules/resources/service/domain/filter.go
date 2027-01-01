package domain

import "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/stype"

// FindFilter identifies a service by Docker ID or by its stack and name.
type FindFilter struct {
	// DockerID is the exact Docker service identifier.
	DockerID string
	// Stack scopes Name. An empty stack identifies unstacked services.
	Stack string
	// Name is the service name without its stack prefix.
	Name string
	// Type optionally restricts the match to one catalog classification.
	Type stype.Type
}

// ExistsFilter checks a stack or one named service within it.
type ExistsFilter struct {
	// Stack is the exact stack name, including "" for unstacked services.
	Stack string
	// Name optionally restricts the check to one service.
	Name string
}

// ListFilter selects a set of services from the catalog.
type ListFilter struct {
	// Stacks match any listed stack, including "" for unstacked services.
	Stacks []string
	// Name is the service name without its stack prefix.
	Name string
	// Type selects services by their catalog classification.
	Type stype.Type
}
