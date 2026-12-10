package analyzer

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
)

type StackAnalyzer interface {
	Analyze(ctx context.Context, stack domain.Stack) []domain.Recommendation
}

type compositeAnalyzer struct {
	analyzers []StackAnalyzer
}

func Composite(analyzers ...StackAnalyzer) StackAnalyzer {
	return &compositeAnalyzer{
		analyzers: analyzers,
	}
}

func (a *compositeAnalyzer) Analyze(ctx context.Context, stack domain.Stack) []domain.Recommendation {
	recs := make([]domain.Recommendation, 0)

	for _, analyzer := range a.analyzers {
		recs = append(recs, analyzer.Analyze(ctx, stack)...)
	}

	return recs
}
