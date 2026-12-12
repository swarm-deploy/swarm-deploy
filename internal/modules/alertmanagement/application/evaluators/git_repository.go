package evaluators

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

// GitRepositoryEvaluator evaluates repository access and removal events.
type GitRepositoryEvaluator struct {
	store domain.Store
}

// NewGitRepositoryEvaluator reads open Git repository incidents.
func NewGitRepositoryEvaluator(store domain.Store) *GitRepositoryEvaluator {
	return &GitRepositoryEvaluator{store: store}
}

// Evaluate returns repository failure, recovery or removal actions.
func (e *GitRepositoryEvaluator) Evaluate(ctx context.Context, event events.Envelope) ([]domain.AlertAction, error) {
	switch source := event.Event.(type) {
	case *events.GitPullFailed:
		openAfter := openImmediately
		if source.Category == events.GitFailureNetwork {
			openAfter = temporaryFailureThreshold
		}
		alert, err := alertForFailure(ctx, e.store, domain.Alert{
			Fingerprint: domain.GitRepositoryUnavailableFingerprint(source.Repository),
			Kind:        domain.AlertKindGitRepositoryUnavailable, ResourceType: domain.ResourceTypeRepository,
			ResourceID: source.Repository, Title: "Git repository unavailable", FailureStage: "git_pull",
		})
		if err != nil {
			return nil, err
		}
		errorCode := string(source.Code)
		if errorCode == "" {
			// Events written before detailed Git failure codes used the broad category as the alert code.
			errorCode = string(source.Category)
		}
		alert.Message, alert.ErrorCode, alert.LatestEventID = source.Description, errorCode, event.ID
		return []domain.AlertAction{domain.NewRecordFailureAction(alert, openAfter, true)}, nil
	case *events.GitPullSucceeded:
		fingerprint := domain.GitRepositoryUnavailableFingerprint(source.Repository)
		return []domain.AlertAction{
			domain.NewResetFailureStreakAction(fingerprint),
			domain.NewResolveAction(fingerprint, event.ID, domain.ResolutionReasonRecovered, "Git repository access recovered"),
		}, nil
	case *events.ConfigurationChanged:
		if source.PreviousRepository == "" {
			return nil, nil
		}
		fingerprint := domain.GitRepositoryUnavailableFingerprint(source.PreviousRepository)
		return []domain.AlertAction{
			domain.NewResetFailureStreakAction(fingerprint),
			domain.NewResolveAction(fingerprint, event.ID,
				domain.ResolutionReasonResourceRemoved, "Git repository removed from configuration"),
		}, nil
	default:
		return nil, nil
	}
}
