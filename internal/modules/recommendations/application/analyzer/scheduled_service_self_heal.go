package analyzer

import (
	"context"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm/consts"
)

// ScheduledServiceSelfHealAnalyzer recommends disabling self-heal for externally scheduled services.
type ScheduledServiceSelfHealAnalyzer struct {
	cfg *config.Config
	now func() time.Time
}

// NewScheduledServiceSelfHealAnalyzer creates an analyzer using current runtime configuration.
func NewScheduledServiceSelfHealAnalyzer(cfg *config.Config) *ScheduledServiceSelfHealAnalyzer {
	return &ScheduledServiceSelfHealAnalyzer{cfg: cfg, now: time.Now}
}

// Analyze checks scheduled services against service, stack, and global self-heal policies.
func (a *ScheduledServiceSelfHealAnalyzer) Analyze(_ context.Context, stack domain.Stack) []domain.Recommendation {
	selfHeal := a.cfg.Spec.GitOps.Sync.Policy.SelfHeal
	for _, configured := range a.cfg.Stacks() {
		if configured.Name == stack.Name && configured.Sync.Policy.SelfHeal != nil {
			selfHeal = *configured.Sync.Policy.SelfHeal
			break
		}
	}

	recs := make([]domain.Recommendation, 0)
	for _, service := range stack.Definition.Compose.Services {
		if !isScheduledService(service) || (hasCronSchedule(service) && legacySchedulerEnabled(service)) {
			continue
		}
		enabled := selfHeal
		policy, specified, err := service.SelfHealPolicy()
		if err != nil {
			// Invalid service policies are rejected by Compose validation.
			continue
		}
		if specified {
			enabled = policy
		}
		changes := scheduledPolicyChanges(service, enabled)
		if len(changes) == 0 {
			continue
		}

		recs = append(recs, domain.Recommendation{
			Type:     domain.TypeServiceSelfHealScheduledService,
			Severity: domain.SeverityMedium,
			Source:   domain.SourceFromStack(stack),
			Subject:  domain.Subject{Stack: stack.Name, Service: service.Name},
			Title:    "Disable self-healing for scheduled service",
			Recommendation: "This service is managed by an external scheduler. Automatic self-healing may interfere " +
				"with scheduled executions. For replicated services, deployment replica management may also interfere. " +
				"Set the remaining deploy labels: " +
				strings.Join(changes, "; ") + ".",
			CreatedAt: a.now(),
		})
	}

	return recs
}

func scheduledPolicyChanges(service compose.Service, selfHeal bool) []string {
	managed, specified, err := service.ReplicasManagedPolicy()
	if err != nil {
		return nil
	}
	var changes []string
	if selfHeal {
		changes = append(changes, labelsdict.ServiceSyncPolicySelfHealLabelKey+`: "false"`)
	}
	replicated := service.Deploy.Mode == "" || service.Deploy.Mode == consts.ServiceModeReplicated
	if replicated && (!specified || managed) {
		changes = append(changes, labelsdict.ServiceSyncPolicyReplicasManagedLabelKey+`: "false"`)
	}
	return changes
}
