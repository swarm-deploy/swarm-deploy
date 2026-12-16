package analyzer

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
)

const swarmCronjobEnableLabel = "swarm.cronjob.enable"

// RestartPolicyUnspecifiedAnalyzer recommends explicit restart policies for long-running services.
type RestartPolicyUnspecifiedAnalyzer struct {
	now func() time.Time
}

// NewRestartPolicyUnspecifiedAnalyzer creates a restart-policy recommendation analyzer.
func NewRestartPolicyUnspecifiedAnalyzer() *RestartPolicyUnspecifiedAnalyzer {
	return &RestartPolicyUnspecifiedAnalyzer{now: time.Now}
}

// Analyze inspects restart policies of long-running Compose services.
func (a *RestartPolicyUnspecifiedAnalyzer) Analyze(_ context.Context, stack domain.Stack) []domain.Recommendation {
	recs := make([]domain.Recommendation, 0)

	for _, service := range stack.Definition.Compose.Services {
		if service.Deploy.RestartPolicy != nil || isNativeJobService(service) || isScheduledService(service) {
			continue
		}

		recs = append(recs, domain.Recommendation{
			Severity: domain.SeverityLow,
			Type:     domain.TypeServiceRestartPolicyUnspecified,
			Source:   domain.SourceFromStack(stack),
			Subject: domain.Subject{
				Stack:   stack.Name,
				Service: service.Name,
			},
			Title:          "Restart policy is unspecified",
			Recommendation: "Explicitly define deploy.restart_policy so restart behavior is documented and predictable",
			CreatedAt:      a.now(),
		})
	}

	return recs
}

func isNativeJobService(service compose.Service) bool {
	mode := strings.ToLower(strings.TrimSpace(service.Deploy.Mode))
	return mode == "replicated-job" || mode == "global-job"
}

func isScheduledService(service compose.Service) bool {
	return hasCronSchedule(service) || legacySchedulerEnabled(service)
}

func hasCronSchedule(service compose.Service) bool {
	_, scheduled := service.Deploy.Labels.Map[labelsdict.CronScheduleLabelKey]
	return scheduled
}

func legacySchedulerEnabled(service compose.Service) bool {
	enabled, err := strconv.ParseBool(strings.TrimSpace(service.Deploy.Labels.Map[swarmCronjobEnableLabel]))
	return err == nil && enabled
}
