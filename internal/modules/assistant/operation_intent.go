package assistant

import (
	"fmt"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
)

// OperationType identifies a mutating operation prepared by the assistant.
type OperationType string

const (
	OperationServiceRestart         OperationType = OperationType(config.AssistantToolNameServiceRestartTrigger)
	OperationServiceReplicasSet     OperationType = OperationType(config.AssistantToolNameServiceReplicasSet)
	OperationServiceSelfHealEnable  OperationType = OperationType(config.AssistantToolNameServiceSelfHealEnable)
	OperationServiceSelfHealDisable OperationType = OperationType(config.AssistantToolNameServiceSelfHealDisable)
	OperationServiceImagePin        OperationType = OperationType(config.AssistantToolNameServiceImagePin)
	OperationDeploySync             OperationType = OperationType(config.AssistantToolNameDeploySyncTrigger)
	OperationSyncPauseSet           OperationType = OperationType(config.AssistantToolNameSyncPauseSet)
	OperationSyncPauseResume        OperationType = OperationType(config.AssistantToolNameSyncPauseResume)
)

// OperationIntent is a supported operation candidate prepared by the assistant.
type OperationIntent struct {
	// Type is the requested operation.
	Type OperationType `json:"type"`
	// Target is the literal operation target from the user message.
	Target string `json:"target,omitempty"`
	// Replicas is the requested replica count, when present.
	Replicas *uint64 `json:"replicas,omitempty"`
	// Scope is stack or service for Pause Sync operations.
	Scope string `json:"scope,omitempty"`
	// ExpiresAt is the absolute pause expiration; nil means no expiration.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func validateOperationIntent(operation *OperationIntent) error {
	if operation == nil {
		return nil
	}

	invalid := func(reason string) error {
		return fmt.Errorf("invalid operation intent: %s", reason)
	}
	switch operation.Type {
	case OperationServiceRestart, OperationServiceSelfHealEnable,
		OperationServiceSelfHealDisable, OperationServiceImagePin:
		if operation.Replicas != nil || operation.Scope != "" || operation.ExpiresAt != nil {
			return invalid("service operation contains unrelated fields")
		}
	case OperationServiceReplicasSet:
		if operation.Scope != "" || operation.ExpiresAt != nil {
			return invalid("replica operation contains unrelated fields")
		}
	case OperationDeploySync:
		if operation.Target != "" || operation.Replicas != nil || operation.Scope != "" || operation.ExpiresAt != nil {
			return invalid("deployment sync operation contains unrelated fields")
		}
	case OperationSyncPauseSet:
		if operation.Scope != "stack" && operation.Scope != "service" {
			return invalid("pause operation contains invalid scope")
		}
	case OperationSyncPauseResume:
		if operation.Replicas != nil || operation.ExpiresAt != nil {
			return invalid("pause resume operation contains unrelated fields")
		}
		if operation.Scope != "stack" && operation.Scope != "service" {
			return invalid("pause resume operation contains invalid scope")
		}
	default:
		return invalid("unsupported operation type")
	}
	return nil
}
