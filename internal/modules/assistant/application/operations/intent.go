package operations

import (
	"fmt"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
)

// OperationType identifies a mutating operation prepared by the assistant.
type OperationType string

const (
	OperationStackPropose           OperationType = OperationType(config.AssistantToolNameStackPropose)
	OperationStackConfirm           OperationType = OperationType(config.AssistantToolNameStackConfirm)
	OperationStackOrphan            OperationType = OperationType(config.AssistantToolNameStackOrphan)
	OperationServiceRestart         OperationType = OperationType(config.AssistantToolNameServiceRestartTrigger)
	OperationServiceReplicasSet     OperationType = OperationType(config.AssistantToolNameServiceReplicasSet)
	OperationServiceSelfHealEnable  OperationType = OperationType(config.AssistantToolNameServiceSelfHealEnable)
	OperationServiceSelfHealDisable OperationType = OperationType(config.AssistantToolNameServiceSelfHealDisable)
	OperationServiceImagePin        OperationType = OperationType(config.AssistantToolNameServiceImagePin)
	OperationDeploySync             OperationType = OperationType(config.AssistantToolNameDeploySyncTrigger)
	OperationSyncPauseSet           OperationType = OperationType(config.AssistantToolNameSyncPauseSet)
	OperationSyncPauseResume        OperationType = OperationType(config.AssistantToolNameSyncPauseResume)
	OperationCronJobStart           OperationType = OperationType(config.AssistantToolNameCronJobStart)
)

// OperationIntent is a supported operation candidate prepared by the assistant.
type OperationIntent struct {
	// Type is the requested operation.
	Type OperationType `json:"type"`
	// Stack optionally provides an explicit Compose stack name.
	Stack string `json:"stack,omitempty"`
	// Service optionally provides an explicit Compose service name.
	Service string `json:"service,omitempty"`
	// Target optionally provides an unresolved target string when stack/service were not separated.
	Target string `json:"target,omitempty"`
	// Replicas is the requested replica count, when present.
	Replicas *uint64 `json:"replicas,omitempty"`
	// Scope is stack or service for Pause Sync operations.
	Scope string `json:"scope,omitempty"`
	// ExpiresAt is the absolute pause expiration; nil means no expiration.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// EffectiveTarget combines structured stack/service fields or falls back to raw target text.
func (o OperationIntent) EffectiveTarget() string {
	stack := strings.TrimSpace(o.Stack)
	service := strings.TrimSpace(o.Service)
	target := strings.TrimSpace(o.Target)
	switch {
	case stack != "" && service != "":
		return stack + "/" + service
	case stack != "" && target != "" && !strings.Contains(target, "/"):
		return stack + "/" + target
	case target != "":
		return target
	case stack != "":
		return stack
	default:
		return service
	}
}

// ValidateIntent checks that an operation intent contains only fields valid for its type.
func ValidateIntent(operation *OperationIntent) error {
	if operation == nil {
		return nil
	}

	invalid := func(reason string) error {
		return fmt.Errorf("invalid operation intent: %s", reason)
	}
	switch operation.Type {
	case OperationStackPropose, OperationStackConfirm, OperationStackOrphan:
		return operation.validateStackTarget()
	case OperationServiceRestart, OperationServiceSelfHealEnable,
		OperationServiceSelfHealDisable, OperationServiceImagePin, OperationCronJobStart:
		if operation.Replicas != nil || operation.Scope != "" || operation.ExpiresAt != nil {
			return invalid("service operation contains unrelated fields")
		}
	case OperationServiceReplicasSet:
		if operation.Scope != "" || operation.ExpiresAt != nil {
			return invalid("replica operation contains unrelated fields")
		}
	case OperationDeploySync:
		if operation.EffectiveTarget() != "" || operation.Replicas != nil ||
			operation.Scope != "" || operation.ExpiresAt != nil {
			return invalid("deployment sync operation contains unrelated fields")
		}
	case OperationSyncPauseSet:
		if operation.Scope != "" && operation.Scope != "stack" && operation.Scope != "service" {
			return invalid("pause operation contains invalid scope")
		}
	case OperationSyncPauseResume:
		if operation.Replicas != nil || operation.ExpiresAt != nil {
			return invalid("pause resume operation contains unrelated fields")
		}
		if operation.Scope != "" && operation.Scope != "stack" && operation.Scope != "service" {
			return invalid("pause resume operation contains invalid scope")
		}
	default:
		return invalid("unsupported operation type")
	}
	return nil
}

func (o OperationIntent) validateStackTarget() error {
	if o.Service != "" || o.Scope != "" || o.Replicas != nil || o.ExpiresAt != nil || o.Stack != "" && o.Target != "" {
		return fmt.Errorf("invalid operation intent: expected a single stack")
	}
	return nil
}
