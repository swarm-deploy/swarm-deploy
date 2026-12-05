package router

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
)

// Route identifies a response profile selected for an assistant request.
type Route string

const (
	RouteGeneral            Route = "general"
	RouteOutOfScope         Route = "out_of_scope"
	RouteNeedsClarification Route = "needs_clarification"
	RoutePlatform           Route = "platform"
	RouteServices           Route = "services"
	RouteCluster            Route = "cluster"
	RouteDeployments        Route = "deployments"
	RouteDiagnostics        Route = "diagnostics"
	RouteLookups            Route = "lookups"
)

var allRoutes = []Route{
	RouteGeneral,
	RouteOutOfScope,
	RouteNeedsClarification,
	RoutePlatform,
	RouteServices,
	RouteCluster,
	RouteDeployments,
	RouteDiagnostics,
	RouteLookups,
}

// OperationType identifies a mutating operation extracted by the router.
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

var allOperationTypes = []OperationType{
	OperationServiceRestart,
	OperationServiceSelfHealEnable,
	OperationServiceSelfHealDisable,
	OperationServiceImagePin,
	OperationServiceReplicasSet,
	OperationDeploySync,
	OperationSyncPauseSet,
	OperationSyncPauseResume,
}

// OperationIntent is a supported operation candidate extracted by the router.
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

// Request contains the user message and recent conversation context to classify.
type Request struct {
	// Message is the latest user message.
	Message string
	// RecentHistory contains preceding conversation turns.
	RecentHistory []conversation.Turn
}

// Result contains a normalized routing decision.
type Result struct {
	// Route is the selected route.
	Route Route
	// Capabilities are the context and tool groups needed for the supported request.
	Capabilities []Capability
	// Operation is the supported mutation to handle through the confirmation flow.
	Operation *OperationIntent
	// ScopedRequest contains the supported parts of a mixed request.
	ScopedRequest string
	// Usage is the token usage of the routing completion.
	Usage conversation.TokenUsage
}

// Router classifies an assistant request.
type Router interface {
	// Route returns the normalized routing decision.
	Route(ctx context.Context, req Request) (Result, error)
}
