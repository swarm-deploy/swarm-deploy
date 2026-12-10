package domain

import (
	serviceType "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/stype"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/knownapp"
)

// Metadata is resolved service metadata.
type Metadata struct {
	// KnownApp is a recognized application identifier.
	KnownApp knownapp.Name `json:"known_app"`
	// Description is a human-readable service description.
	Description string `json:"description"`
	// Type is a normalized service classification.
	Type serviceType.Type `json:"type"`
	// RepositoryURL is a source repository URL resolved from service labels.
	RepositoryURL string `json:"repository_url"`
	// RepositoryProvider identifies the source repository provider when known.
	RepositoryProvider string `json:"repository_provider,omitempty"`
	// Links is a list of additional service-related links resolved from service labels.
	Links []Link `json:"links"`
}

// Link is an additional service-related URL.
type Link struct {
	// Type is a human-readable link type.
	Type string `json:"type"`
	// URL is a link target.
	URL string `json:"url"`
}
