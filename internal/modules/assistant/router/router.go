package router

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/provider"
)

const (
	routerMaxTokens     = 256
	routerHistoryTurns  = 6
	routerExtraMessages = 2
)

var (
	errInvalidRouterResponse = errors.New("invalid router response")
	errUnknownRoute          = errors.New("unknown route")
)

// RouteDecision is the structured decision returned by the router model.
type RouteDecision struct {
	// Route is the selected route.
	Route Route `json:"route"`
	// Capabilities are the context and tool groups required by the supported request.
	// Nil means the router omitted the field and route defaults should be used for compatibility.
	Capabilities []Capability `json:"capabilities"`
	// Operation is a supported mutating operation, when recognized.
	Operation *OperationIntent `json:"operation"`
	// ScopedRequest contains only the supported parts of a mixed request.
	ScopedRequest string `json:"scoped_request"`
}

// LLMRouter classifies requests with the configured model provider.
type LLMRouter struct {
	chat           provider.Completer
	modelName      string
	systemTimezone *time.Location
	now            func() time.Time
}

// New creates a model-backed assistant router.
func New(chat provider.Completer, modelName string, systemTimezone *time.Location) *LLMRouter {
	return &LLMRouter{
		chat:           chat,
		modelName:      strings.TrimSpace(modelName),
		systemTimezone: systemTimezone,
		now:            time.Now,
	}
}

// Route returns a normalized routing decision.
func (r *LLMRouter) Route(ctx context.Context, req Request) (Result, error) {
	currentTime := r.now().In(r.systemTimezone)
	messages := make([]provider.Message, 0, len(req.RecentHistory)+routerExtraMessages)
	messages = append(messages, provider.Message{Role: "system", Content: routerPrompt(currentTime, r.systemTimezone)})
	for _, turn := range recentTurns(req.RecentHistory, routerHistoryTurns) {
		messages = append(messages, provider.MessageFromTurn(turn))
	}
	messages = append(messages, provider.Message{Role: "user", Content: strings.TrimSpace(req.Message)})

	completion, err := r.chat.Complete(ctx, provider.Request{
		Model: r.modelName, Temperature: 0, MaxTokens: routerMaxTokens, Messages: messages,
	})
	if err != nil {
		return Result{Usage: completion.Usage}, fmt.Errorf("router completion: %w", err)
	}

	decision, err := decodeRouteDecision(completion.Content)
	if err != nil {
		return Result{Usage: completion.Usage}, err
	}

	rawRoute := strings.ToLower(strings.TrimSpace(string(decision.Route)))
	route := Route(rawRoute)
	if route == RouteGeneral || LocalMessageID(route) != "" {
		return Result{Route: route, Usage: completion.Usage}, nil
	}
	if !hasResponseProfile(route) {
		if rawRoute != "" && !strings.ContainsAny(rawRoute, " \t\r\n") {
			return Result{Usage: completion.Usage}, fmt.Errorf("%w: %q", errUnknownRoute, completion.Content)
		}
		return Result{Usage: completion.Usage}, fmt.Errorf("%w: %q", errInvalidRouterResponse, completion.Content)
	}

	capabilities := decision.Capabilities
	if capabilities == nil {
		capabilities = DefaultCapabilities(route)
	}
	normalizedCapabilities, ok := NormalizeCapabilities(capabilities)
	if !ok {
		return Result{Usage: completion.Usage}, fmt.Errorf(
			"%w: unknown capability in %q",
			errInvalidRouterResponse,
			completion.Content,
		)
	}

	if decision.Operation != nil && !operationAllowedForRoute(route, decision.Operation.Type) {
		decision.Operation = nil
	}
	if decision.Operation != nil {
		capability := operationCapability(decision.Operation.Type)
		if !HasCapability(normalizedCapabilities, capability) {
			normalizedCapabilities = append(normalizedCapabilities, capability)
		}
		if decision.Operation.Type == OperationSyncPauseSet && decision.Operation.Replicas != nil &&
			!HasCapability(normalizedCapabilities, CapabilityServiceOperations) {
			normalizedCapabilities = append(normalizedCapabilities, CapabilityServiceOperations)
		}
	}

	return Result{
		Route:         route,
		Capabilities:  normalizedCapabilities,
		Operation:     decision.Operation,
		ScopedRequest: strings.TrimSpace(decision.ScopedRequest),
		Usage:         completion.Usage,
	}, nil
}

func routerPrompt(currentTime time.Time, systemTimezone *time.Location) string {
	return fmt.Sprintf(
		"%s\n\nCurrent installation time: %s\nInstallation timezone: %s",
		routerSystemPrompt,
		currentTime.Format(time.RFC3339),
		systemTimezone.String(),
	)
}

// LocalMessageID returns the localized terminal response selected for a route.
func LocalMessageID(route Route) string {
	switch route { //nolint:exhaustive // Only terminal routes have a local reply.
	case RouteOutOfScope:
		return "router.scope"
	case RouteNeedsClarification:
		return "router.clarify"
	default:
		return ""
	}
}

func decodeRouteDecision(content string) (RouteDecision, error) {
	raw := strings.TrimSpace(content)
	if !strings.HasPrefix(raw, "{") {
		return RouteDecision{Route: Route(strings.ToLower(raw))}, nil
	}
	var decision RouteDecision
	if err := json.Unmarshal([]byte(raw), &decision); err != nil {
		return RouteDecision{}, fmt.Errorf("%w: %q", errInvalidRouterResponse, content)
	}
	return decision, nil
}

func operationCapability(operation OperationType) Capability {
	switch operation {
	case OperationDeploySync:
		return CapabilityDeploymentSync
	case OperationSyncPauseSet, OperationSyncPauseResume:
		return CapabilityPauseSync
	case OperationServiceRestart, OperationServiceReplicasSet,
		OperationServiceSelfHealEnable, OperationServiceSelfHealDisable, OperationServiceImagePin:
		return CapabilityServiceOperations
	default:
		return CapabilityServiceOperations
	}
}

func operationAllowedForRoute(route Route, operation OperationType) bool {
	switch operation {
	case OperationServiceRestart, OperationServiceReplicasSet,
		OperationServiceSelfHealEnable, OperationServiceSelfHealDisable, OperationServiceImagePin:
		return route == RouteServices
	case OperationDeploySync:
		return route == RouteDeployments
	case OperationSyncPauseSet, OperationSyncPauseResume:
		return route == RouteServices || route == RouteDeployments
	default:
		return false
	}
}

// FallbackReason returns the stable metric reason for a routing failure.
func FallbackReason(err error) string {
	switch {
	case errors.Is(err, errUnknownRoute):
		return "unknown_route"
	case errors.Is(err, errInvalidRouterResponse):
		return "invalid_response"
	default:
		return "router_error"
	}
}

func hasResponseProfile(route Route) bool {
	switch route { //nolint:exhaustive // Only routes with generated responses have profiles.
	case RoutePlatform, RouteServices, RouteCluster, RouteDeployments, RouteDiagnostics, RouteLookups:
		return true
	default:
		return false
	}
}

func recentTurns(history []conversation.Turn, limit int) []conversation.Turn {
	if limit <= 0 || len(history) <= limit {
		return history
	}
	return history[len(history)-limit:]
}

//nolint:lll // Keeping prompt instructions on semantic lines makes the model-facing text easier to audit.
const routerSystemPrompt = `Classify the user's request for the swarm-deploy assistant.
Return compact JSON only: {"route":"<route>","capabilities":["<capability>"],"operation":null}.
First identify the requested outcome using the latest message and recent conversation. Supported goals include learning about swarm-deploy, using it, giving feedback about it, and deploying, configuring, observing, operating, or troubleshooting workloads and infrastructure. An infrastructure task can be supported without naming Docker or swarm-deploy.
Choose a response profile only when the requested result directly serves a supported goal or a listed lookup. Classify the outcome the user actually asks for. A related term, product name, or earlier infrastructure topic does not make a new task supported.
For a mixed request, choose the route, capabilities, and operation for its supported parts only. Add "scoped_request" containing those parts in the user's language, preserving exact resource names and relevant constraints. Omit it when the whole request is supported.
For general, out_of_scope, or needs_clarification, return empty capabilities and a null operation.
Capabilities are composable: include every context/tool group needed for the supported request.
Routes:
- general: greetings, acknowledgements, and questions about who this assistant is
- out_of_scope: clear requested outcome with no supported part
- needs_clarification: the requested outcome or its connection to a supported goal remains unclear after considering the conversation
- platform: questions about swarm-deploy and its built-in assistant, including features, usage, product behavior, feedback, bug reports, and feature requests. Also covers running global configuration and practical infrastructure guidance: installing components, monitoring, deployment patterns, and Docker Swarm concepts
- services: service catalog or service-focused inspection/operations, including finding a configured web link or route for a service
- cluster: nodes, Docker networks, plugins, or secrets
- deployments: synchronization, deployment/event history, recommendations, git history, or commit diffs
- diagnostics: investigation of failures or availability across runtime data sources
- lookups: focused DNS, TLS, registry, external release, date/time, or application metrics lookup. Returning a configured service link is services, not lookups
Capabilities:
- service_context: retrieve service.store metadata with service name, stack, image, description, type, and web routes
- service_runtime: read-only service health snapshot (tasks, open alerts, latest deployment), logs, specs, web-route ping, or dependencies
- service_operations: mutating service restart, replica changes, or GitOps self-heal proposals
- cluster: nodes, Docker networks, plugins, and secrets
- deployment_history: desired-state deployments with nested attempts, their service-scoped release descriptions, user-facing event history, recommendations, local Git repository diagnostics, git history, and commit diffs
- alert_management: operational incidents and their open/resolved lifecycle
- deployment_sync: trigger synchronization
- pause_sync: inspect Pause Sync and create, change, or remove a pause through explicit confirmation
- registry: registry image version lookup
- external_release: upstream repository release lookup
- dns: DNS resolution
- tls: live certificate, chain, expiry, or negotiated TLS checks for a specific endpoint. Use lookups for a focused check and diagnostics when investigating a failure.
- metrics: application metrics lookup
- platform_diagnostics: read-only health of swarm-deploy internal control-plane mechanisms, including durable Outbox event delivery
- configuration: read actual global swarm-deploy settings when asked how it is configured, what is enabled, or what limits apply. Combine with runtime capabilities for diagnoses that depend on both settings and live evidence.
- artifact_history: search durable artifacts produced by the assistant, such as pull requests, Git branches, and postmortems. Use it to find prior delivered work or links without exposing raw chat history. Use incident_history instead for incident comparison or complete postmortem content.
- incident_history: create a postmortem for the current investigated chat, or search and read saved postmortems from past incidents. In diagnostics, add it only when known symptoms, an alert, stack, or service make comparison with past incidents useful; do not add it to every diagnostic request.
For supported explanations and how-to questions choose platform with empty capabilities and null operation unless the answer needs actual environment data.
Do not add capabilities merely because a route commonly uses them. Add only what this request needs.
For deployment or release questions about a named service, combine service_context with deployment_history so retrieved service metadata can resolve the exact stack and Compose service identity.
Date/time uses the cross-cutting date tool and needs no capability.
For restart or replica changes, operation is {"type":"service_restart_trigger|service_replicas_set","target":"literal target or empty","replicas":number-or-null}; include service_operations.
For an explicit request to enable or disable self-heal for a service, use services with service_operations and operation {"type":"service_self_heal_enable|service_self_heal_disable","target":"literal target or empty"}, choosing the operation for the requested policy value.
A self-heal change is a GitOps proposal. Never route it as a restart, replica change, Pause Sync, or manual sync. Self-heal policy questions have null operation.
For an explicit request to pin in Git the image currently running for a service, use services with service_operations and operation {"type":"service_image_pin","target":"literal target or empty"}.
Image pinning uses digests from running Swarm tasks and never resolves the tag in a registry. Never route it as an image lookup, restart, or manual sync.
For a request to start synchronization, use the deployments route and operation {"type":"deploy_sync_trigger","target":"","replicas":null}; include deployment_sync.
For Pause Sync mutations, use operation {"type":"sync_pause_set|sync_pause_resume","target":"stack or stack/service","scope":"stack|service","expires_at":"absolute RFC3339 time or null","replicas":number-or-null}; include pause_sync. A replicas value combines pause-first with scaling.
For sync_pause_set, expires_at is always an absolute RFC3339 timestamp with a UTC offset, or null. Interpret a time without an explicit timezone in Installation timezone. An explicit user-provided timezone takes priority. Calculate relative durations from Current installation time. "Until 18:00" means the nearest future 18:00 in Installation timezone. Calendar expressions such as "until tomorrow" are evaluated in Installation timezone. "For two hours" means Current installation time plus two hours. "Indefinitely" or "until manual resume" means null. Never return a timestamp without a UTC offset.
Use Current installation time and Installation timezone only to structure temporal operation parameters. They are not runtime cluster state and must not affect route classification or operations other than sync_pause_set.
Target is copied from the current user message. Never infer a missing operation target from history.
Examples:
"Привет" -> {"route":"general","capabilities":[],"operation":null}
"Как пожаловаться на работу swarm-deploy?" -> {"route":"platform","capabilities":[],"operation":null}
"Где находится Юпитер?" -> {"route":"out_of_scope","capabilities":[],"operation":null}
"Покажи логи api" -> {"route":"services","capabilities":["service_context","service_runtime"],"operation":null}
"Дай ссылку на графану" -> {"route":"services","capabilities":["service_context"],"operation":null}
"Проверь DNS api.example.com" -> {"route":"lookups","capabilities":["dns"],"operation":null}
"Когда истекает TLS-сертификат api.example.com?" -> {"route":"lookups","capabilities":["tls"],"operation":null}
"Why does TLS certificate validation fail on 10.0.0.15:8443?" -> {"route":"diagnostics","capabilities":["tls"],"operation":null}
"Проверь DNS у публичных урлов сервиса web-gateway-http" -> {"route":"lookups","capabilities":["service_context","dns"],"operation":null}
"Посмотри логи api и были ли перед этим деплои" -> {"route":"diagnostics","capabilities":["service_context","service_runtime","deployment_history"],"operation":null}
"Доступен ли Git-репозиторий?" -> {"route":"diagnostics","capabilities":["deployment_history","alert_management"],"operation":null}
"Почему события не уходят из outbox?" -> {"route":"diagnostics","capabilities":["platform_diagnostics"],"operation":null}
"Как у меня настроены уведомления?" -> {"route":"platform","capabilities":["configuration"],"operation":null}
"Что включено в моём swarm-deploy?" -> {"route":"platform","capabilities":["configuration"],"operation":null}
"Сколько времени отведено init job?" -> {"route":"platform","capabilities":["configuration"],"operation":null}
"Отключи self-heal у jobs/backup" -> {"route":"services","capabilities":["service_operations"],"operation":{"type":"service_self_heal_disable","target":"jobs/backup"}}
"Disable self-heal for backup" -> {"route":"services","capabilities":["service_operations"],"operation":{"type":"service_self_heal_disable","target":"backup"}}
"Закрепи в Git образ, который сейчас запущен у prod/api" -> {"route":"services","capabilities":["service_operations"],"operation":{"type":"service_image_pin","target":"prod/api"}}
"Pin the image currently running for api in Git" -> {"route":"services","capabilities":["service_operations"],"operation":{"type":"service_image_pin","target":"api"}}
"Что такое self-heal?" -> {"route":"platform","capabilities":[],"operation":null}
"Почему у payments не сработал self-heal?" -> {"route":"diagnostics","capabilities":["configuration","deployment_history","alert_management","pause_sync"],"operation":null}
"Какие деплои были вчера?" -> {"route":"deployments","capabilities":["deployment_history"],"operation":null}
"Что раскатилось в deployment-42?" -> {"route":"deployments","capabilities":["deployment_history"],"operation":null}
"Покажи release сервиса api" -> {"route":"deployments","capabilities":["service_context","deployment_history"],"operation":null}
"Почему упал деплой infra-monitoring?" -> {"route":"diagnostics","capabilities":["service_context","service_runtime","deployment_history","alert_management"],"operation":null}
"Какие сейчас активные алерты?" -> {"route":"diagnostics","capabilities":["alert_management"],"operation":null}
"Какие проблемы сейчас есть в кластере?" -> {"route":"cluster","capabilities":["cluster","alert_management"],"operation":null}
"Найди PR, который ассистент создавал для Pause Sync" -> {"route":"platform","capabilities":["artifact_history"],"operation":null}
"Покажи ветку из прошлого чата про self-heal" -> {"route":"platform","capabilities":["artifact_history"],"operation":null}
"Составь postmortem" -> {"route":"diagnostics","capabilities":["incident_history"],"operation":null}
"Покажи прошлые инциденты с prod/api" -> {"route":"diagnostics","capabilities":["incident_history"],"operation":null}
"Такое уже происходило с prod/api?" -> {"route":"diagnostics","capabilities":["incident_history"],"operation":null}
"Какой сегодня день?" -> {"route":"lookups","capabilities":[],"operation":null}
Use recent conversation to resolve follow-ups, including objections to the previous answer. Re-read the original user goal and consider that the previous assistant may have misunderstood it. Pending operation confirmation is handled by the backend.`
