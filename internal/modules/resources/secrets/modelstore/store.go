package modelstore

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/model"
)

// Filter combines exact criteria for persisted secret metadata.
type Filter struct {
	// IDs match any listed Docker secret identifier.
	IDs []string
	// Names match any listed Docker secret name.
	Names []string
}

// Store persists and queries a secret metadata snapshot.
type Store interface {
	// List returns matching secrets sorted by name and identifier.
	List(ctx context.Context, filter Filter) ([]model.Secret, error)
	// Find returns a unique match, nil when absent, or an error for ambiguous matches.
	Find(ctx context.Context, filter Filter) (*model.Secret, error)
	// Replace atomically replaces the complete metadata snapshot.
	Replace(ctx context.Context, secrets []model.Secret) error
}
