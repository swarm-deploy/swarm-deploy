//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=$GOFILE -destination=mocks.go -package=operations

package operations

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

// ServiceStore reads current service metadata used for operation target resolution.
type ServiceStore interface {
	// List returns matching service metadata records.
	List(ctx context.Context, filter servicedomain.ListFilter) ([]servicedomain.Info, error)
}

// SyncPauseTargetResolver reads GitOps-owned Pause Sync state to validate pending operation targets.
type SyncPauseTargetResolver interface {
	// GetStack returns Pause Sync state for a GitOps stack.
	GetStack(ctx context.Context, stack string) (syncpause.StackState, error)
	// GetService returns Pause Sync state for a GitOps service.
	GetService(ctx context.Context, stack, service string) (syncpause.ServiceState, error)
}
