package router

import (
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
)

// Route identifies the orchestration path recorded in request diagnostics.
type Route string

const (
	// RouteSingleLoop identifies the unified tool-calling assistant loop.
	RouteSingleLoop Route = "single_loop"
)

// OperationType identifies a mutating operation staged through confirmation.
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

// OperationIntent is a supported mutating operation candidate staged by the assistant.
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
