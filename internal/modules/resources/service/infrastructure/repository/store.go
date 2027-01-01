//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=$GOFILE -destination=mocks.go -package=repository

package repository

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

// Store persists and queries service metadata snapshots.
type Store interface {
	// ReplaceUnmanagedSnapshot replaces only externally owned services, reporting actual changes.
	ReplaceUnmanagedSnapshot(ctx context.Context, services []domain.Info) (bool, error)

	// List returns matching services in stack and name order.
	List(ctx context.Context, filter domain.ListFilter) ([]domain.Info, error)
	// Exists checks for a match without decoding service metadata.
	Exists(ctx context.Context, filter domain.ExistsFilter) (bool, error)
	// Find returns a unique match, nil when absent, or an error for ambiguous matches.
	Find(ctx context.Context, filter domain.FindFilter) (*domain.Info, error)
	// ReplaceStackOnce applies the managed stack once per source event, reporting actual changes.
	ReplaceStackOnce(
		ctx context.Context, sourceEventID string, stackName string, services []domain.Info,
	) (bool, error)
	// ReplaceStack replaces only the GitOps-owned part of a stack, adopting matching external entries.
	ReplaceStack(ctx context.Context, stackName string, services []domain.Info) error
}
