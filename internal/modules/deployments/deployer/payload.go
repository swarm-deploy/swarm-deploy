package deployer

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/converter"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/services"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

type applyPayload struct {
	deadline          time.Time
	baseline          []swarm.StackService
	changed           []string
	updateGenerations map[string]services.UpdateGeneration
}

func (p *applyPayload) stageContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, p.deadline)
}

type deployStackPayload struct {
	applyPayload
	stackName           string
	sourceComposePath   string
	desired             compose.Compose
	converted           *converter.StackSpec
	resolved            resolvedResources
	result              Result
	retryFailedUpdates  bool
	unresolvedServices  []string
	beforeUpdate        func(context.Context, string, services.UpdateGeneration) (func(context.Context) error, error)
	onVerificationStart func(context.Context)
}

type deployServicePayload struct {
	applyPayload
	verifyOnly        bool
	stackName         string
	sourceComposePath string
	serviceName       string
	desired           compose.Compose
	prepared          compose.Compose
	converted         *converter.StackSpec
	resolved          resolvedResources
	result            Result
}
