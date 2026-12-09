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

// ValidateOperationIntent enforces the same intent contract for routing and tool-based preparation.
func ValidateOperationIntent(operation *OperationIntent) error {
	return validateOperationIntent(operation)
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
const routerSystemPrompt = `Classify the user's request for the swarm-deploy assistant using the provided response schema.
Use latest message and history. Supported: swarm-deploy learning/usage/feedback and infrastructure/workload deployment, configuration, observation, operations or troubleshooting, even without naming Docker. Related terms alone are insufficient.
An elliptical follow-up remains part of the preceding supported task when history resolves its subject; omitted identity alone is not needs_clarification. Re-read the goal on objections.
For mixed requests, put only supported parts in scoped_request (user's language, exact names and constraints); otherwise set scoped_request to "".
For general, out_of_scope, or needs_clarification, return capabilities=[] and operation=null.
Read-only inspection, including timeline follow-ups, requires operation=null. Operations require a mutation requested now; history/offers or route=deployments do not authorize sync.
Select needed capabilities, not route defaults; read-only capabilities can expand. Explanations/how-to use platform with capabilities=[] unless live data is needed. Date/time uses the built-in date tool and needs no capability. Combine service_context + deployment_history for deployment/release questions about a named service.

Routes:
- general: greetings, thanks, who this assistant is
- out_of_scope: clear request with no supported part
- needs_clarification: requested outcome or supported goal remains unclear after considering conversation
- platform: swarm-deploy features, usage, feedback/bugs/feature requests, global config, Docker Swarm/infra guidance
- services: service catalog, service inspection/operations, or finding a configured service web link
- cluster: Swarm nodes, Docker networks, plugins, secrets
- deployments: sync, deployment/event history, releases, recommendations, git diagnostics/history/diffs
- diagnostics: failure or availability investigation across runtime sources
- lookups: focused DNS, TLS, registry, external release, date/time, or app metrics lookup. Returning a configured service link is services, not lookups.

Capabilities:
- service_context: service.store metadata (name, stack, image, description, routes)
- service_runtime: read-only service health snapshot, logs, tasks, spec, web-route ping, dependencies
- service_operations: mutating restart, replicas, self-heal toggle, or image pin
- cluster: nodes, networks, plugins, secrets
- resource_profiles: CPU/RAM limits/reservations, OOM/leaks/throttling, timelines, headroom/consumers
- docker_events: Docker Engine history (OOM, die, exit codes, tasks, services, stacks, networks, nodes); combine with diagnostics, services, cluster or deployments
- deployment_history: deployment timelines/slow rollouts, releases, events, recommendations, Git
- alert_management: open/resolved operational alerts
- deployment_sync: trigger manual synchronization
- pause_sync: inspect Pause Sync or confirm pause/resume changes
- registry: container registry image version lookup
- external_release: upstream repository release lookup
- dns: DNS resolution
- tls: live TLS certificate/chain/expiry check (lookups for focused check, diagnostics for failure investigation)
- metrics: application metrics lookup
- platform_diagnostics: swarm-deploy internal health (e.g. Outbox event delivery)
- configuration: global swarm-deploy settings (combine with runtime capabilities when diagnosis needs both)
- artifact_history: search assistant-created PRs, Git branches, and postmortem links
- incident_history: generate a postmortem for this chat or search/read saved postmortems (add in diagnostics only when comparing past incidents is useful)

Operations (fields in order: type, target, replicas, scope, expires_at; unused strings="", unused replicas/expires_at=null; copy target literally from current message, never from history; backend handles confirmation):
- service_restart_trigger (route=services, cap=service_operations): target
- service_replicas_set (route=services, cap=service_operations): target, replicas=non-negative int or null if omitted
- service_self_heal_enable | service_self_heal_disable (route=services, cap=service_operations): target (GitOps proposal; policy questions have operation=null)
- service_image_pin (route=services, cap=service_operations): target (pins running Swarm task digest in Git; never route as registry lookup/restart/sync)
- deploy_sync_trigger (route=deployments, cap=deployment_sync): only an explicit request to start synchronization; never viewing deployment history
- sync_pause_set (route=services|deployments, cap=pause_sync): target=stack or stack/service, replicas=non-negative int or null (combines pause+scale), scope="stack"|"service", expires_at=RFC3339 with UTC offset or null
- sync_pause_resume (route=services|deployments, cap=pause_sync): target=stack or stack/service, replicas=null, scope="stack"|"service", expires_at=null

Temporal rules for sync_pause_set only (never let Current installation time/Installation timezone affect other routes/operations):
expires_at must be absolute RFC3339 with UTC offset, or null ("indefinitely"/"until manual resume"). Interpret bare times and calendar terms ("until tomorrow", nearest future "until 18:00") in Installation timezone; explicit user timezone wins; compute relative durations ("for 2 hours") from Current installation time.

Examples:
- "Привет" -> general; []
- "Где находится Юпитер?" -> out_of_scope; []
- "Что такое self-heal?" -> platform; []
- "Как у меня настроены уведомления?" -> platform; configuration
- "Дай ссылку на графану" -> services; service_context
- "Покажи логи api" -> services; service_context + service_runtime
- "Проверь DNS api.example.com" -> lookups; dns
- "Когда истекает TLS-сертификат api.example.com?" -> lookups; tls
- "Why does TLS certificate validation fail on 10.0.0.15:8443?" -> diagnostics; tls
- "Какой сегодня день?" -> lookups; []
- "Отключи self-heal у jobs/backup" -> services; service_operations; op=service_self_heal_disable target=jobs/backup
- "Закрепи в Git образ, который сейчас запущен у prod/api" -> services; service_operations; op=service_image_pin target=prod/api
- Assistant offers a deployment timeline; user "да, покажи таймлайн" -> deployments; deployment_history; operation=null
- "Что раскатилось в deployment-42?" -> deployments; deployment_history
- "Покажи release сервиса api" -> deployments; service_context + deployment_history
- "Почему упал деплой infra-monitoring?" -> diagnostics; service_context + service_runtime + deployment_history + alert_management
- "Почему у payments не сработал self-heal?" -> diagnostics; configuration + deployment_history + alert_management + pause_sync
- "Почему контейнеры api падали с OOM?" -> diagnostics; service_context + docker_events + resource_profiles
- "Что происходило с сетями на нодах?" -> cluster; cluster + docker_events
- "Какие проблемы сейчас есть в кластере?" -> cluster; cluster + alert_management
- "Почему события не уходят из outbox?" -> diagnostics; platform_diagnostics
- "Найди PR, который ассистент создавал для Pause Sync" -> platform; artifact_history
- "Покажи ветку из прошлого чата про self-heal" -> platform; artifact_history
- "Составь postmortem" -> diagnostics; incident_history
- "Покажи прошлые инциденты с prod/api" -> diagnostics; incident_history
- Conversation: user "Проверь конфиги nginx-proxy"; assistant reports the service inspection; user "Секция volume заполнена?" -> services; service_context + service_runtime`
