// Package modelstore persists assistant postmortem domain models.
package modelstore

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
)

// Repository stores and queries postmortems.
type Repository interface {
	// Upsert creates or replaces the postmortem for its source chat and returns the persisted record.
	Upsert(ctx context.Context, postmortem model.Postmortem) (model.Postmortem, error)
	// Get returns one postmortem by ID.
	Get(ctx context.Context, id string) (model.Postmortem, bool, error)
	// Search returns compact matching records ordered newest first.
	Search(ctx context.Context, filter model.SearchFilter) ([]model.Summary, error)
}
