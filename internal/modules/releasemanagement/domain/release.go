// Package domain defines the Release Management read model.
package domain

import "time"

// Release is one external release observed for exactly one stack service.
type Release struct {
	// ID is the internal immutable release identifier.
	ID string `db:"id" json:"id"`
	// StackName is the deployed stack containing the service.
	StackName string `db:"stack_name" json:"stack_name"`
	// ServiceName is the Compose service within StackName.
	ServiceName string `db:"service_name" json:"service_name"`
	// Source identifies the external system that supplied the release.
	Source string `db:"source" json:"source"`
	// ExternalID identifies the release within Source.
	ExternalID string `db:"external_id" json:"external_id"`
	// Revision identifies the application source for this release, if supplied.
	Revision string `db:"revision" json:"revision,omitempty"`
	// Author identifies the release author supplied by the external system.
	Author string `db:"author" json:"author"`
	// Body is full untrusted external Markdown.
	Body string `db:"body" json:"body"`
	// CreatedAt is when swarm-deploy first observed this release identity.
	CreatedAt time.Time `db:"created_at" json:"created_at"`
	// UpdatedAt is the newest deployment event that refreshed release metadata.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// ListFilter selects releases using stable cursor pagination.
type ListFilter struct {
	// StackName restricts releases to one stack.
	StackName string
	// ServiceName restricts releases to one Compose service name.
	ServiceName string
	// DeploymentID restricts releases to those linked to one Deployment.
	DeploymentID string
	// Limit bounds returned releases; values outside 1..100 use 20.
	Limit int
	// Cursor continues a previous newest-first page.
	Cursor string
}

// Page is a stable cursor page of releases.
type Page struct {
	// Releases contains matching releases in newest-first order.
	Releases []Release `json:"releases"`
	// NextCursor continues after the last returned release, when more exist.
	NextCursor string `json:"next_cursor,omitempty"`
}

// Projection is one release-to-deployment observation from a durable lifecycle event.
type Projection struct {
	// Release contains the service-scoped release snapshot.
	Release Release
	// DeploymentID is the logical reference to the Deployment module entity.
	DeploymentID string
	// ObservedAt is the durable event occurrence time used for ordering replays.
	ObservedAt time.Time
}
