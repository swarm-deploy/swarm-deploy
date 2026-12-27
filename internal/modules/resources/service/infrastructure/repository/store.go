//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=$GOFILE -destination=mocks.go -package=repository

package repository

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

// Store persists and queries service metadata snapshots.
type Store interface {
	// ReleaseStack retains only the listed GitOps services as external and drops the rest.
	ReleaseStack(ctx context.Context, stack string, retained []string) (bool, error)
	// ReplaceUnmanagedSnapshot replaces only externally owned services, reporting actual changes.
	ReplaceUnmanagedSnapshot(ctx context.Context, services []domain.Info) (bool, error)

	// ReadAll returns a copy of all saved services.
	ReadAll(ctx context.Context) ([]domain.Info, error)
	// ReadByStack returns services for an exact persisted stack in service-name order.
	ReadByStack(ctx context.Context, stackName string) ([]domain.Info, error)
	// StackExists reports whether a non-empty exact stack has any persisted service.
	StackExists(ctx context.Context, stackName string) (bool, error)
	// Get returns saved service metadata by stack and service names.
	Find(ctx context.Context, stackName string, serviceName string) (domain.Info, bool, error)
	// ReplaceStackOnce applies the managed stack once per source event, reporting actual changes.
	ReplaceStackOnce(
		ctx context.Context, sourceEventID string, stackName string, services []domain.Info,
	) (bool, error)
	// ReplaceStack replaces only the GitOps-owned part of a stack, adopting matching external entries.
	ReplaceStack(ctx context.Context, stackName string, services []domain.Info) error
}
