package analyzer

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
)

type ResourcesUnspecifiedAnalyzer struct {
	now func() time.Time
}

func NewResourcesUnspecifiedAnalyzer() *ResourcesUnspecifiedAnalyzer {
	return &ResourcesUnspecifiedAnalyzer{
		now: time.Now,
	}
}

func (a *ResourcesUnspecifiedAnalyzer) Analyze(_ context.Context, stack domain.Stack) []domain.Recommendation {
	recs := make([]domain.Recommendation, 0)

	for _, service := range stack.Definition.Compose.Services {
		rec := a.analyze(service)
		if rec == nil {
			continue
		}

		rec.Subject = domain.Subject{
			Stack:   stack.Name,
			Service: service.Name,
		}
		rec.CreatedAt = a.now()
		rec.Source = domain.SourceFromStack(stack)
		recs = append(recs, *rec)
	}

	return recs
}

func (a *ResourcesUnspecifiedAnalyzer) analyze(srv compose.Service) *domain.Recommendation {
	if srv.Deploy.Resources == nil {
		return &domain.Recommendation{
			Severity:       domain.SeverityMedium,
			Type:           domain.TypeServiceResourcesUnspecified,
			Title:          "Service with unspecified resources",
			Recommendation: "Specify deploy.resources for the service",
		}
	}

	if srv.Deploy.Resources.Limits == nil {
		return &domain.Recommendation{
			Severity:       domain.SeverityMedium,
			Type:           domain.TypeServiceResourcesLimitsUnspecified,
			Title:          "Service with unspecified limits of resources",
			Recommendation: "Specify deploy.resources.limits for the service",
		}
	}

	return nil
}
