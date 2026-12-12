package services

import (
	"errors"
	"fmt"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// RegistryAuthTargets selects services needing credential maintenance before spec conversion.
// Successful creates, ordinary updates and maintenance share the same per-service acknowledgements.
func (a *Applier) RegistryAuthTargets(
	stackName string, desired compose.Services, live []swarm.StackService,
) ([]string, error) {
	byName := make(map[string]swarm.StackService, len(live))
	for _, service := range live {
		byName[service.Name] = service
	}

	var targets []string
	var lookupErrors []error
	for _, service := range desired {
		auth, err := a.authManager.ResolveImage(service.Image)
		if err != nil {
			lookupErrors = append(lookupErrors, fmt.Errorf("service %s registry authentication: %w", service.Name, err))
			continue
		}
		current, exists := byName[service.Name]
		if !a.authRefreshRequired(stackName, current.ID, auth) {
			continue
		}
		// Deferral never acknowledges credentials. Recheck live eligibility on the next sweep,
		// including an externally managed replicated service becoming idle at zero replicas.
		if exists && (!authOnlyUpdateSafe(current.ServiceSpec) ||
			(current.UpdateStatus != nil && current.UpdateStatus.State != swarm.ServiceUpdateStateCompleted)) {
			continue
		}
		targets = append(targets, service.Name)
	}
	return targets, errors.Join(lookupErrors...)
}
