package analyzer

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
)

// CronServiceAnalyzer checks Compose services against the Cron Controller launch contract.
type CronServiceAnalyzer struct {
	now func() time.Time
}

// NewCronServiceAnalyzer creates an analyzer for Cron Controller service settings.
func NewCronServiceAnalyzer() *CronServiceAnalyzer {
	return &CronServiceAnalyzer{now: time.Now}
}

// Analyze reports incompatible scheduler, restart, and update settings.
func (a *CronServiceAnalyzer) Analyze(_ context.Context, stack domain.Stack) []domain.Recommendation {
	var recs []domain.Recommendation
	for _, service := range stack.Definition.Compose.Services {
		if !hasCronSchedule(service) {
			continue
		}
		base := domain.Recommendation{
			Severity:  domain.SeverityMedium,
			Source:    domain.SourceFromStack(stack),
			Subject:   domain.Subject{Stack: stack.Name, Service: service.Name},
			CreatedAt: a.now(),
		}
		if legacySchedulerEnabled(service) {
			warning := base
			warning.Type = domain.TypeServiceCronDualScheduler
			warning.Title = "Two schedulers manage this service"
			warning.Recommendation = "Disable one scheduler to prevent overlapping launches."
			recs = append(recs, warning)
			continue
		}
		if service.Deploy.RestartPolicy == nil || service.Deploy.RestartPolicy.Condition != "none" {
			restart := base
			restart.Type = domain.TypeServiceCronRestartPolicy
			restart.Title = "Cron Controller requires restart condition none"
			restart.Recommendation = "Set deploy.restart_policy.condition to none so a scheduled task runs once."
			recs = append(recs, restart)
		}
		if service.Deploy.UpdateConfig != nil && service.Deploy.UpdateConfig.FailureAction == "rollback" {
			rollback := base
			rollback.Type = domain.TypeServiceCronAutomaticRollback
			rollback.Title = "Automatic rollback conflicts with Cron Controller"
			rollback.Recommendation = "Remove deploy.update_config.failure_action: rollback."
			recs = append(recs, rollback)
		}
	}
	return recs
}
