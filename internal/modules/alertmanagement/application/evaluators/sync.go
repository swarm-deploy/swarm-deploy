package evaluators

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
)

const processInterruptionFailureThreshold = 2

const (
	syncFailureDiagnostic = "Synchronization failed during %s. No detailed diagnostic was recorded."
	interruptedDiagnostic = "Deployment outcome is unknown after interruption during %s. " +
		"No detailed diagnostic was recorded."
)

// SyncEvaluator evaluates failures and recoveries of stack synchronization.
type SyncEvaluator struct {
	store  domain.Store
	stacks config.StackProvider
}

// NewSyncEvaluator reads open sync incidents and recognizes removed stacks.
func NewSyncEvaluator(store domain.Store, stacks config.StackProvider) *SyncEvaluator {
	return &SyncEvaluator{store: store, stacks: stacks}
}

// Evaluate returns actions for a deployment, preparation or interruption event.
func (e *SyncEvaluator) Evaluate(ctx context.Context, event events.Envelope) ([]domain.AlertAction, error) {
	switch source := event.Event.(type) {
	case *events.DeployFailed:
		diagnostic := source.Error
		if diagnostic == nil {
			if logs := strings.TrimSpace(strings.Join(source.Logs, "\n")); logs != "" {
				diagnostic = errors.New(logs)
			}
		}
		return e.failure(ctx, domain.Alert{
			ResourceID: source.StackName, Title: "Synchronization failed",
			FailureStage: source.Stage, ErrorCode: source.ErrorCode, DeploymentID: source.DeploymentID,
			Commit: source.Commit, LatestEventID: event.ID,
		}, source.Error, diagnostic, syncFailureDiagnostic)
	case *events.DeployPreparationFailed:
		return e.failure(ctx, domain.Alert{
			ResourceID: source.StackName, Title: "Synchronization failed",
			FailureStage: source.Stage, ErrorCode: source.ErrorCode, Commit: source.Commit, LatestEventID: event.ID,
		}, source.Error, source.Error, syncFailureDiagnostic)
	case *events.DeployInterrupted:
		return e.failure(ctx, domain.Alert{
			ResourceID: source.StackName, Title: "Synchronization outcome unknown",
			FailureStage: source.Stage, ErrorCode: source.Reason, DeploymentID: source.DeploymentID,
			Commit: source.Commit, LatestEventID: event.ID,
		}, source.Error, source.Error, interruptedDiagnostic)
	case *events.DeploySuccess:
		fingerprint := domain.SyncFailedFingerprint(source.StackName)
		return []domain.AlertAction{
			domain.NewResetFailureStreakAction(fingerprint),
			domain.NewResolveAction(deletionFingerprint(source.StackName), event.ID,
				domain.ResolutionReasonRecovered, "Stack restored and synchronized"),
			domain.NewResolveAction(fingerprint, event.ID,
				domain.ResolutionReasonRecovered, "Synchronization completed successfully"),
		}, nil
	default:
		return nil, nil
	}
}

func (e *SyncEvaluator) failure(
	ctx context.Context, incoming domain.Alert, cause, diagnostic error, fallbackFormat string,
) ([]domain.AlertAction, error) {
	incoming.Fingerprint = domain.SyncFailedFingerprint(incoming.ResourceID)
	if e.stackRemoved(incoming.ResourceID) {
		return []domain.AlertAction{domain.NewResetFailureStreakAction(incoming.Fingerprint)}, nil
	}

	incoming.Kind = domain.AlertKindSyncFailed
	incoming.ResourceType = domain.ResourceTypeStack
	alert, err := alertForFailure(ctx, e.store, incoming)
	if err != nil {
		return nil, err
	}
	alert.Title, alert.FailureStage, alert.ErrorCode = incoming.Title, incoming.FailureStage, incoming.ErrorCode
	alert.DeploymentID, alert.Commit, alert.LatestEventID = incoming.DeploymentID, incoming.Commit, incoming.LatestEventID
	if message := faults.SafeDiagnostic(diagnostic); message != "" && message != incoming.ErrorCode {
		alert.Message = message
	} else if alert.Message == "" {
		stage := incoming.FailureStage
		if stage == "" {
			stage = "an unknown stage"
		}
		alert.Message = fmt.Sprintf(fallbackFormat, stage)
	}

	findings, openAfter := classifySyncFailure(cause)
	if incoming.ErrorCode == events.DeployInterruptReasonProcessInterrupted {
		openAfter = processInterruptionFailureThreshold
	}
	return []domain.AlertAction{domain.NewRecordFailureAction(alert, openAfter, true, findings...)}, nil
}

func classifySyncFailure(err error) ([]domain.Finding, uint64) {
	causes := faults.Causes(err)
	if len(causes) == 0 {
		if classified, ok := errors.AsType[faults.Error](err); ok && classified.Temporary() {
			return nil, temporaryFailureThreshold
		}
		return nil, openImmediately
	}
	findings := make([]domain.Finding, 0, len(causes))
	openAfter := temporaryFailureThreshold
	for _, cause := range causes {
		findings = append(findings, domain.Finding{Code: cause.Code, Summary: cause.Summary})
		if !cause.Temporary {
			openAfter = openImmediately
		}
	}
	return findings, openAfter
}

func (e *SyncEvaluator) stackRemoved(stackName string) bool {
	readiness, ok := e.stacks.(interface{ Ready() bool })
	if !ok || !readiness.Ready() {
		return false
	}
	for _, stack := range e.stacks.Stacks() {
		if stack.Name == stackName {
			return false
		}
	}
	return true
}
