package router

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
)

const (
	routerMaxTokens     = 256
	routerHistoryTurns  = 6
	routerExtraMessages = 2
)

var (
	errInvalidRouterResponse    = errors.New("invalid router response")
	errUnknownRoute             = errors.New("unknown route")
	errRouterRefusal            = errors.New("router model refused the request")
	errEmptyRouterResponse      = errors.New("router model returned empty content")
	errIncompleteRouterResponse = errors.New("router model returned an incomplete response")
)

// RouteDecision is the structured decision returned by the router model.
type RouteDecision struct {
	// Route is the selected route.
	Route Route `json:"route"`
	// Capabilities are the context and tool groups required by the supported request.
	Capabilities []Capability `json:"capabilities"`
	// Operation is a supported mutating operation, when recognized.
	Operation *OperationIntent `json:"operation"`
	// ScopedRequest contains only the supported parts of a mixed request.
	ScopedRequest string `json:"scoped_request"`
}

// LLMRouter classifies requests with the configured model provider.
type LLMRouter struct {
	chat           llm.Completer
	modelName      string
	systemTimezone *time.Location
	now            func() time.Time
}

// New creates a model-backed assistant router.
func New(chat llm.Completer, modelName string, systemTimezone *time.Location) *LLMRouter {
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
	messages := make([]llm.Message, 0, len(req.RecentHistory)+routerExtraMessages)
	messages = append(messages, llm.Message{Role: "system", Content: routerPrompt(currentTime, r.systemTimezone)})
	for _, turn := range recentTurns(req.RecentHistory, routerHistoryTurns) {
		messages = append(messages, conversation.MessageForModel(turn))
	}
	messages = append(messages, llm.Message{Role: "user", Content: strings.TrimSpace(req.Message)})

	completion, err := r.chat.Complete(ctx, llm.CompletionRequest{
		Model: r.modelName, Temperature: 0, MaxTokens: routerMaxTokens, Messages: messages,
		StructuredOutput: &llm.StructuredOutput{
			Name: routeDecisionSchemaName, Description: routeDecisionSchemaDescription, Schema: routeDecisionSchema(),
		},
	})
	if err != nil {
		return Result{Usage: conversation.TokenUsageFromLLM(completion.Usage)}, fmt.Errorf("router completion: %w", err)
	}

	decision, err := decodeRouterCompletion(completion)
	if err != nil {
		return Result{Usage: conversation.TokenUsageFromLLM(completion.Usage)}, err
	}
	result, err := normalizeRouteDecision(decision)
	result.Usage = conversation.TokenUsageFromLLM(completion.Usage)
	return result, err
}

func decodeRouterCompletion(completion llm.CompletionResponse) (RouteDecision, error) {
	if strings.TrimSpace(completion.Refusal) != "" {
		return RouteDecision{}, errRouterRefusal
	}
	if finishReason := strings.TrimSpace(completion.FinishReason); finishReason != "" && finishReason != "stop" {
		return RouteDecision{}, errIncompleteRouterResponse
	}
	if strings.TrimSpace(completion.Content) == "" {
		return RouteDecision{}, errEmptyRouterResponse
	}
	return decodeRouteDecision(completion.Content)
}

func normalizeRouteDecision(decision RouteDecision) (Result, error) {
	rawRoute := strings.ToLower(strings.TrimSpace(string(decision.Route)))
	route := Route(rawRoute)
	if !slices.Contains(allRoutes, route) {
		if rawRoute != "" && !strings.ContainsAny(rawRoute, " \t\r\n") {
			return Result{}, errUnknownRoute
		}
		return Result{}, errInvalidRouterResponse
	}

	normalizedCapabilities, ok := NormalizeCapabilities(decision.Capabilities)
	if !ok {
		return Result{}, fmt.Errorf("%w: unknown capability", errInvalidRouterResponse)
	}
	if err := validateOperationIntent(decision.Operation); err != nil {
		return Result{}, err
	}

	normalizedCapabilities, err := addOperationCapabilities(route, decision.Operation, normalizedCapabilities)
	if err != nil {
		return Result{}, err
	}
	if route == RouteGeneral || LocalMessageID(route) != "" {
		normalizedCapabilities = nil
	}

	return Result{
		Route:         route,
		Capabilities:  normalizedCapabilities,
		Operation:     decision.Operation,
		ScopedRequest: strings.TrimSpace(decision.ScopedRequest),
	}, nil
}

func validateOperationIntent(operation *OperationIntent) error {
	if operation == nil {
		return nil
	}

	invalid := func(reason string) error {
		return fmt.Errorf("%w: %s", errInvalidRouterResponse, reason)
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
	}
	return nil
}

func addOperationCapabilities(
	route Route,
	operation *OperationIntent,
	capabilities []Capability,
) ([]Capability, error) {
	if operation == nil {
		return capabilities, nil
	}
	if !operationAllowedForRoute(route, operation.Type) {
		return nil, fmt.Errorf("%w: operation is not allowed for route", errInvalidRouterResponse)
	}

	capability := operationCapability(operation.Type)
	if !HasCapability(capabilities, capability) {
		capabilities = append(capabilities, capability)
	}
	if operation.Type == OperationSyncPauseSet && operation.Replicas != nil &&
		!HasCapability(capabilities, CapabilityServiceOperations) {
		capabilities = append(capabilities, CapabilityServiceOperations)
	}
	return capabilities, nil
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
	var fields map[string]any
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return RouteDecision{}, errInvalidRouterResponse
	}
	for _, required := range []string{"route", "capabilities", "operation", "scoped_request"} {
		if _, ok := fields[required]; !ok {
			return RouteDecision{}, fmt.Errorf("%w: missing %s", errInvalidRouterResponse, required)
		}
	}

	var decision RouteDecision
	if err := json.Unmarshal([]byte(raw), &decision); err != nil {
		return RouteDecision{}, errInvalidRouterResponse
	}
	if decision.Capabilities == nil {
		return RouteDecision{}, fmt.Errorf("%w: capabilities must be an array", errInvalidRouterResponse)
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
	if !slices.Contains(allOperationTypes, operation) {
		return false
	}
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
	case errors.Is(err, errRouterRefusal):
		return "refusal"
	case errors.Is(err, errEmptyRouterResponse):
		return "empty_response"
	case errors.Is(err, errIncompleteRouterResponse):
		return "incomplete_response"
	case errors.Is(err, errUnknownRoute):
		return "unknown_route"
	case errors.Is(err, errInvalidRouterResponse):
		return "invalid_response"
	default:
		return "router_error"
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
Return the routing decision through the provided response schema.
First identify the requested outcome using the latest message and recent conversation. Supported goals include learning about swarm-deploy, using it, giving feedback about it, and deploying, configuring, observing, operating, or troubleshooting workloads and infrastructure. An infrastructure task can be supported without naming Docker or swarm-deploy.
Choose a response profile only when the requested result directly serves a supported goal or a listed lookup. Classify the outcome the user actually asks for. A related term, product name, or earlier infrastructure topic does not make a new task supported.
An elliptical follow-up remains part of the preceding supported task when recent conversation identifies the referenced resource, property, section, result, or action. The user does not need to repeat a service or stack name in that case. Missing repeated resource identity alone is not a reason to choose needs_clarification.
For a mixed request, choose the route, capabilities, and operation for its supported parts only. Set scoped_request to those parts in the user's language, preserving exact resource names and relevant constraints. Set scoped_request to an empty string when the whole request is supported.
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
Every non-null operation contains type, target, replicas, scope, and expires_at in that order. Use an empty string for an unused target or scope and null for unused replicas or expires_at.
For restart, operation is {"type":"service_restart_trigger","target":"literal target or empty","replicas":null,"scope":"","expires_at":null}; include service_operations.
For replica changes, operation is {"type":"service_replicas_set","target":"literal target or empty","replicas":non-negative integer or null,"scope":"","expires_at":null}; include service_operations. Use null when the user requests a replica change without specifying the count; the backend will ask for it while preserving the resolved service target.
For an explicit request to enable or disable self-heal for a service, use services with service_operations and operation {"type":"service_self_heal_enable|service_self_heal_disable","target":"literal target or empty","replicas":null,"scope":"","expires_at":null}, choosing the operation for the requested policy value.
A self-heal change is a GitOps proposal. Never route it as a restart, replica change, Pause Sync, or manual sync. Self-heal policy questions have null operation.
For an explicit request to pin in Git the image currently running for a service, use services with service_operations and operation {"type":"service_image_pin","target":"literal target or empty","replicas":null,"scope":"","expires_at":null}.
Image pinning uses digests from running Swarm tasks and never resolves the tag in a registry. Never route it as an image lookup, restart, or manual sync.
For a request to start synchronization, use the deployments route and operation {"type":"deploy_sync_trigger","target":"","replicas":null,"scope":"","expires_at":null}; include deployment_sync.
For setting Pause Sync, use operation {"type":"sync_pause_set","target":"stack or stack/service","replicas":non-negative integer or null,"scope":"stack|service","expires_at":"absolute RFC3339 time or null"}; include pause_sync. A replicas value combines pause-first with scaling.
For resuming Pause Sync, use operation {"type":"sync_pause_resume","target":"stack or stack/service","replicas":null,"scope":"stack|service","expires_at":null}; include pause_sync.
For sync_pause_set, expires_at is always an absolute RFC3339 timestamp with a UTC offset, or null. Interpret a time without an explicit timezone in Installation timezone. An explicit user-provided timezone takes priority. Calculate relative durations from Current installation time. "Until 18:00" means the nearest future 18:00 in Installation timezone. Calendar expressions such as "until tomorrow" are evaluated in Installation timezone. "For two hours" means Current installation time plus two hours. "Indefinitely" or "until manual resume" means null. Never return a timestamp without a UTC offset.
Use Current installation time and Installation timezone only to structure temporal operation parameters. They are not runtime cluster state and must not affect route classification or operations other than sync_pause_set.
For a non-null operation, target is copied from the current user message. Never infer a missing operation target from history. Read-only follow-ups may resolve their resource from recent conversation.
Examples:
"Привет" -> general; no capabilities; no operation
"Как пожаловаться на работу swarm-deploy?" -> platform; no capabilities; no operation
"Где находится Юпитер?" -> out_of_scope; no capabilities; no operation
"Покажи логи api" -> services; service_context + service_runtime
"Дай ссылку на графану" -> services; service_context
"Проверь DNS api.example.com" -> lookups; dns
"Когда истекает TLS-сертификат api.example.com?" -> lookups; tls
"Why does TLS certificate validation fail on 10.0.0.15:8443?" -> diagnostics; tls
"Проверь DNS у публичных урлов сервиса web-gateway-http" -> lookups; service_context + dns
"Посмотри логи api и были ли перед этим деплои" -> diagnostics; service_context + service_runtime + deployment_history
"Доступен ли Git-репозиторий?" -> diagnostics; deployment_history + alert_management
"Как у меня настроены уведомления?" -> platform; configuration
"Что включено в моём swarm-deploy?" -> platform; configuration
"Сколько времени отведено init job?" -> platform; configuration
"Отключи self-heal у jobs/backup" -> services; service_operations; service_self_heal_disable target jobs/backup
"Disable self-heal for backup" -> services; service_operations; service_self_heal_disable target backup
"Закрепи в Git образ, который сейчас запущен у prod/api" -> services; service_operations; service_image_pin target prod/api
"Pin the image currently running for api in Git" -> services; service_operations; service_image_pin target api
"Что такое self-heal?" -> platform; no capabilities; no operation
"Почему у payments не сработал self-heal?" -> diagnostics; configuration + deployment_history + alert_management + pause_sync
"Какие деплои были вчера?" -> deployments; deployment_history
"Что раскатилось в deployment-42?" -> deployments; deployment_history
"Покажи release сервиса api" -> deployments; service_context + deployment_history
"Почему упал деплой infra-monitoring?" -> diagnostics; service_context + service_runtime + deployment_history + alert_management
"Какие сейчас активные алерты?" -> diagnostics; alert_management
"Какие проблемы сейчас есть в кластере?" -> cluster; cluster + alert_management
"Почему события не уходят из outbox?" -> diagnostics; platform_diagnostics
"Найди PR, который ассистент создавал для Pause Sync" -> platform; artifact_history
"Покажи ветку из прошлого чата про self-heal" -> platform; artifact_history
"Составь postmortem" -> diagnostics; incident_history
"Покажи прошлые инциденты с prod/api" -> diagnostics; incident_history
"Такое уже происходило с prod/api?" -> diagnostics; incident_history
"Какой сегодня день?" -> lookups; no capabilities
Conversation: user "Проверь конфиги nginx-proxy"; assistant reports the service inspection; user "Секция volume заполнена?" -> services; service_context + service_runtime
Use recent conversation to resolve follow-ups, including objections to the previous answer. Re-read the original user goal and consider that the previous assistant may have misunderstood it. Use needs_clarification only when the requested outcome or supported profile remains unclear after resolving contextual references. Pending operation confirmation is handled by the backend.`
