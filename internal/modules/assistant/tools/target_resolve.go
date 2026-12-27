package tools

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	gitopsmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

const (
	targetResolveAlertLimit    = 50
	targetResolveMaxCandidates = 10
	targetResolveMinTextRunes  = 2
)

// SemanticServiceFinder provides optional semantic fallback when exact/lexical lookup finds no matches.
type SemanticServiceFinder interface {
	// FindServices returns services semantically related to query along with any embedding token usage.
	FindServices(ctx context.Context, query string) ([]servicedomain.Info, assistantdomain.TokenUsage, error)
}

// TargetResolve deterministically resolves a short service name, stack, domain, or phrase
// across the service catalog, GitOps runtime/configured stacks, and open alerts.
type TargetResolve struct {
	services    ServicesReader
	gitopsState modelstore.ReadStore      // optional
	stacks      func() []config.StackSpec // optional
	alerts      AlertReader               // optional
	semantic    SemanticServiceFinder     // optional
}

type targetResolveRequest struct {
	// Query is a short service name, stack/service, stack_service, stack name, domain, or description.
	Query string `json:"query"`
}

type targetCandidate struct {
	// Stack is the Docker Swarm stack name.
	Stack string `json:"stack"`
	// Service is the service name within the stack.
	Service string `json:"service"`
	// FullName is the full Swarm service name (stack_service or standalone name).
	FullName string `json:"full_name"`
	// InCatalog reports whether the service currently exists in the persisted service catalog.
	InCatalog bool `json:"in_catalog"`
	// Managed reports whether swarm-deploy GitOps manages the service.
	Managed bool `json:"managed"`
	// MatchSource records how the candidate was found (catalog, gitops, config, alert, semantic).
	MatchSource string `json:"match_source"`
	// SyncStatus is the latest GitOps sync status when tracked in GitOps runtime state.
	SyncStatus gitopsmodel.SyncStatus `json:"sync_status,omitempty"`
	// SyncError is the latest GitOps sync error code when tracked in GitOps runtime state.
	SyncError string `json:"sync_error,omitempty"`
	// OpenAlertIDs lists open alert IDs matching this candidate's stack or service.
	OpenAlertIDs []string `json:"open_alert_ids,omitempty"`
}

type targetResolveResponse struct {
	// Query is the normalized lookup query.
	Query string `json:"query"`
	// Status is unique, ambiguous, or not_found.
	Status string `json:"status"`
	// Candidates lists matching targets across live catalog, GitOps state, and open alerts.
	Candidates []targetCandidate `json:"candidates"`
	// RelatedAlerts lists open alerts linked to the candidates or matching the query.
	RelatedAlerts []alertSummaryResponse `json:"related_alerts,omitempty"`
	// Guidance explains the next deterministic step.
	Guidance string `json:"guidance,omitempty"`
}

// NewTargetResolve creates the target_resolve tool.
func NewTargetResolve(
	services ServicesReader,
	gitopsState modelstore.ReadStore,
	stacks func() []config.StackSpec,
	alerts AlertReader,
	semantic SemanticServiceFinder,
) *TargetResolve {
	return &TargetResolve{
		services:    services,
		gitopsState: gitopsState,
		stacks:      stacks,
		alerts:      alerts,
		semantic:    semantic,
	}
}

// Definition returns tool metadata visible to the model.
func (*TargetResolve) Definition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name:     config.AssistantToolNameTargetResolve,
		Tier:     routing.ToolTierCore,
		Category: "services",
		Description: "Resolve a short service name, stack/service, stack_service, stack name, domain, or description " +
			"across the service catalog (managed and external), GitOps runtime/configured stacks (including services " +
			"that failed before entering the catalog), and open alerts. Call this first whenever the user gives a " +
			"short or unclear service name. If status=ambiguous and related_alerts uniquely matches a specific alert " +
			"or failure symptom the user asked about, inspect that alert_id directly with incident_context_get; " +
			"otherwise ask the user which candidate they mean before scoped reads or mutations.",
		ParametersJSONSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"query"},
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"minLength":   1,
					"description": "Service name, stack/service, stack_service, stack name, domain, or description.",
				},
			},
		},
		Request: targetResolveRequest{},
	}
}

// Execute resolves query deterministically across catalog, GitOps state, alerts, and semantic fallback.
func (t *TargetResolve) Execute(ctx context.Context, request routing.Request) (routing.Response, error) {
	parsed, err := convertRequestPayload[targetResolveRequest](request.Payload)
	if err != nil {
		return routing.Response{}, err
	}
	query := strings.TrimSpace(parsed.Query)
	if query == "" {
		return routing.Response{}, fmt.Errorf("query must not be empty")
	}

	catalogServices, err := t.services.ReadAll(ctx)
	if err != nil {
		return routing.Response{}, fmt.Errorf("read service catalog: %w", err)
	}

	candidatesByKey := make(map[string]*targetCandidate)
	matchCatalogTargets(catalogServices, query, candidatesByKey)
	t.matchGitOpsRuntimeTargets(ctx, query, candidatesByKey)
	t.matchConfiguredStackTargets(query, candidatesByKey)

	alerts := t.openAlerts(ctx)
	addAlertServiceCandidates(alerts, query, candidatesByKey)
	usage := t.matchSemanticTargets(ctx, query, candidatesByKey)
	relatedAlerts := attachMatchingAlerts(alerts, query, candidatesByKey)

	candidates := sortedCandidates(candidatesByKey, targetResolveMaxCandidates)
	status, guidance := classifyTargetResolution(candidates, relatedAlerts)

	return routing.Response{
		Payload: targetResolveResponse{
			Query:         query,
			Status:        status,
			Candidates:    candidates,
			RelatedAlerts: relatedAlerts,
			Guidance:      guidance,
		},
		Usage: usage,
	}, nil
}

func addCatalogCandidate(candidates map[string]*targetCandidate, svc servicedomain.Info, source string) {
	key := candidateKey(svc.Stack, svc.Name)
	if existing, ok := candidates[key]; ok {
		existing.InCatalog = true
		existing.Managed = svc.Managed
		if svc.FullName != "" {
			existing.FullName = svc.FullName
		}
		return
	}
	candidates[key] = &targetCandidate{
		Stack:       svc.Stack,
		Service:     svc.Name,
		FullName:    fullServiceName(svc.Stack, svc.Name, svc.FullName),
		InCatalog:   true,
		Managed:     svc.Managed,
		MatchSource: source,
	}
}

func matchCatalogTargets(catalogServices []servicedomain.Info, query string, candidates map[string]*targetCandidate) {
	for _, svc := range servicedomain.MatchServiceTarget(catalogServices, query) {
		addCatalogCandidate(candidates, svc, "catalog")
	}
	if len(candidates) > 0 {
		return
	}
	qLower := strings.ToLower(query)
	for _, svc := range catalogServices {
		if strings.EqualFold(svc.Stack, query) || matchesServiceRouteOrText(svc, qLower) {
			addCatalogCandidate(candidates, svc, "catalog")
		}
	}
}

func (t *TargetResolve) matchGitOpsRuntimeTargets(
	ctx context.Context, query string, candidates map[string]*targetCandidate,
) {
	if t.gitopsState == nil {
		return
	}
	runtime, err := t.gitopsState.Read(ctx)
	if err != nil {
		return
	}
	for stackName, stackState := range runtime.Stacks {
		if len(stackState.Services) == 0 && strings.EqualFold(stackName, query) {
			candidates[candidateKey(stackName, "")] = &targetCandidate{Stack: stackName,
				FullName: stackName, Managed: true, MatchSource: "gitops"}
		}
		for svcName, svcState := range stackState.Services {
			if !matchesTargetQuery(stackName, svcName, query) {
				continue
			}
			upsertGitOpsCandidate(candidates, stackName, svcName, svcState)
		}
	}
}

func upsertGitOpsCandidate(
	candidates map[string]*targetCandidate, stackName, svcName string, svcState gitopsmodel.Service,
) {
	key := candidateKey(stackName, svcName)
	existing, ok := candidates[key]
	if !ok {
		existing = &targetCandidate{
			Stack:       stackName,
			Service:     svcName,
			FullName:    fullServiceName(stackName, svcName, ""),
			InCatalog:   false,
			Managed:     true,
			MatchSource: "gitops",
		}
		candidates[key] = existing
	}
	existing.SyncStatus = svcState.SyncStatus
	existing.SyncError = svcState.SyncError
}

func (t *TargetResolve) matchConfiguredStackTargets(query string, candidates map[string]*targetCandidate) {
	if len(candidates) > 0 || t.stacks == nil {
		return
	}
	for _, spec := range t.stacks() {
		if !strings.EqualFold(strings.TrimSpace(spec.Name), query) {
			continue
		}
		key := candidateKey(spec.Name, "")
		if _, exists := candidates[key]; !exists {
			candidates[key] = &targetCandidate{
				Stack:       spec.Name,
				FullName:    spec.Name,
				InCatalog:   false,
				Managed:     true,
				MatchSource: "config",
			}
		}
	}
}

func (t *TargetResolve) matchSemanticTargets(
	ctx context.Context, query string, candidates map[string]*targetCandidate,
) assistantdomain.TokenUsage {
	if len(candidates) > 0 || t.semantic == nil {
		return assistantdomain.TokenUsage{}
	}
	semanticMatches, usage, err := t.semantic.FindServices(ctx, query)
	if err != nil {
		return usage
	}
	for _, svc := range semanticMatches {
		if len(candidates) >= targetResolveMaxCandidates {
			break
		}
		addCatalogCandidate(candidates, svc, "semantic")
	}
	return usage
}

func (t *TargetResolve) openAlerts(ctx context.Context) []alertdomain.Alert {
	if t.alerts == nil {
		return nil
	}
	alerts, err := t.alerts.List(ctx, alertdomain.ListFilter{
		Status: alertdomain.AlertStatusOpen,
		Limit:  targetResolveAlertLimit,
	})
	if err != nil {
		return nil
	}
	return alerts
}

func addAlertServiceCandidates(
	alerts []alertdomain.Alert, query string, candidates map[string]*targetCandidate,
) {
	for _, alert := range alerts {
		if alert.ResourceType != alertdomain.ResourceTypeService {
			continue
		}
		stack, svc, ok := strings.Cut(alert.ResourceID, "/")
		if !ok || !matchesTargetQuery(stack, svc, query) {
			continue
		}
		key := candidateKey(stack, svc)
		if _, exists := candidates[key]; !exists {
			candidates[key] = &targetCandidate{
				Stack:       stack,
				Service:     svc,
				FullName:    fullServiceName(stack, svc, ""),
				InCatalog:   false,
				Managed:     true,
				MatchSource: "alert",
			}
		}
	}
}

func attachMatchingAlerts(
	alerts []alertdomain.Alert, query string, candidates map[string]*targetCandidate,
) []alertSummaryResponse {
	qLower := strings.ToLower(query)
	var related []alertSummaryResponse
	for _, alert := range alerts {
		// A text match on an external target does not relate it to a workload.
		if len(candidates) > 0 && (alert.ResourceType == alertdomain.ResourceTypeMessenger ||
			alert.ResourceType == alertdomain.ResourceTypeRepository) {
			continue
		}
		matched := false
		for _, cand := range candidates {
			if alertMatchesCandidate(alert, cand) {
				if !slices.Contains(cand.OpenAlertIDs, alert.ID) {
					cand.OpenAlertIDs = append(cand.OpenAlertIDs, alert.ID)
				}
				matched = true
			}
		}
		if !matched && (strings.EqualFold(alert.ResourceID, query) ||
			strings.Contains(strings.ToLower(alert.ResourceID), qLower)) {
			matched = true
		}
		if matched {
			related = append(related, toAlertSummaryResponse(alert))
		}
	}
	return related
}

func alertMatchesCandidate(alert alertdomain.Alert, cand *targetCandidate) bool {
	if cand.Stack == "" {
		return false
	}
	if alert.ResourceType == alertdomain.ResourceTypeStack {
		return strings.EqualFold(alert.ResourceID, cand.Stack)
	}
	return alert.ResourceType == alertdomain.ResourceTypeService && cand.Service != "" &&
		strings.EqualFold(alert.ResourceID, cand.Stack+"/"+cand.Service)
}

func matchesTargetQuery(stack, service, query string) bool {
	if strings.EqualFold(service, query) || strings.EqualFold(stack, query) {
		return true
	}
	if stack != "" && service != "" {
		if strings.EqualFold(stack+"/"+service, query) || strings.EqualFold(stack+"_"+service, query) {
			return true
		}
	}
	return false
}

func matchesServiceRouteOrText(svc servicedomain.Info, qLower string) bool {
	if len([]rune(qLower)) < targetResolveMinTextRunes {
		return false
	}
	for _, route := range svc.WebRoutes {
		if strings.Contains(strings.ToLower(route.From.Domain), qLower) ||
			strings.Contains(strings.ToLower(route.From.Address), qLower) {
			return true
		}
	}
	return strings.Contains(strings.ToLower(svc.Description), qLower)
}

func candidateKey(stack, service string) string {
	return strings.ToLower(strings.TrimSpace(stack)) + "/" + strings.ToLower(strings.TrimSpace(service))
}

func fullServiceName(stack, service, existing string) string {
	if strings.TrimSpace(existing) != "" {
		return existing
	}
	if stack == "" {
		return service
	}
	return stack + "_" + service
}

func sortedCandidates(m map[string]*targetCandidate, limit int) []targetCandidate {
	items := make([]targetCandidate, 0, len(m))
	for _, item := range m {
		slices.Sort(item.OpenAlertIDs)
		items = append(items, *item)
	}
	slices.SortFunc(items, func(a, b targetCandidate) int {
		if a.InCatalog != b.InCatalog {
			if a.InCatalog {
				return -1
			}
			return 1
		}
		if c := strings.Compare(a.Stack, b.Stack); c != 0 {
			return c
		}
		return strings.Compare(a.Service, b.Service)
	})
	if len(items) > limit {
		items = items[:limit]
	}
	return items
}

func classifyTargetResolution(
	candidates []targetCandidate, relatedAlerts []alertSummaryResponse,
) (string, string) {
	switch len(candidates) {
	case 0:
		return "not_found", "No matching service or stack target was found."
	case 1:
		c := candidates[0]
		if !c.InCatalog {
			return "unique", fmt.Sprintf("Unique target %s/%s found in GitOps state (not in live service catalog). "+
				"Use incident_context_get or deployment_list for details.", c.Stack, c.Service)
		}
		return "unique", fmt.Sprintf("Unique target resolved: stack=%q service=%q full_name=%q.",
			c.Stack, c.Service, c.FullName)
	default:
		if len(relatedAlerts) > 0 {
			return "ambiguous", "Multiple targets match this query. If the user asked about a specific alert or " +
				"failure symptom that uniquely matches one entry in related_alerts (for example by error_code, " +
				"kind, or title), inspect that alert_id directly with incident_context_get instead of asking the " +
				"user to pick a stack. Otherwise ask the user which stack/service they mean before running " +
				"scoped reads or mutations."
		}
		return "ambiguous", "Multiple distinct targets match this query. Ask the user which stack/service they mean " +
			"before running scoped reads or mutations, unless the user explicitly asked about all matches."
	}
}
