package tools

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

const (
	targetResolveDeploymentLimit = 20
	targetResolveAlertLimit      = 20
	targetResolveMaxCandidates   = 10
	targetResolveMinTextRunes    = 2
)

// SemanticServiceFinder provides optional semantic fallback when exact/lexical lookup finds no matches.
type SemanticServiceFinder interface {
	// FindServices returns services semantically related to query.
	FindServices(ctx context.Context, query string) ([]servicedomain.Info, error)
}

// TargetResolve deterministically resolves a short service name, stack, domain, or phrase
// across the service catalog, deployment history, and open alerts.
type TargetResolve struct {
	services    ServicesReader
	deployments DeploymentReader
	alerts      AlertReader
	semantic    SemanticServiceFinder // optional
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
	// Managed reports whether swarm-deploy GitOps manages the catalog service.
	Managed bool `json:"managed"`
	// MatchSource records how the candidate was found (catalog, deployment, semantic).
	MatchSource string `json:"match_source"`
	// LatestDeploymentID is the newest observed deployment ID for this candidate when available.
	LatestDeploymentID string `json:"latest_deployment_id,omitempty"`
	// LatestDeploymentStatus is the status of LatestDeploymentID when available.
	LatestDeploymentStatus deploymentmodel.Status `json:"latest_deployment_status,omitempty"`
	// OpenAlertIDs lists open alert IDs matching this candidate's stack or service.
	OpenAlertIDs []string `json:"open_alert_ids,omitempty"`
}

type targetResolveResponse struct {
	// Query is the normalized lookup query.
	Query string `json:"query"`
	// Status is unique, ambiguous, or not_found.
	Status string `json:"status"`
	// Candidates lists matching targets across live catalog and failed/historical deployments.
	Candidates []targetCandidate `json:"candidates"`
	// RelatedAlerts lists open alerts linked to the candidates or matching the query.
	RelatedAlerts []alertSummaryResponse `json:"related_alerts,omitempty"`
	// Guidance explains the next deterministic step.
	Guidance string `json:"guidance,omitempty"`
}

// NewTargetResolve creates the target_resolve tool.
func NewTargetResolve(
	services ServicesReader,
	deployments DeploymentReader,
	alerts AlertReader,
	semantic SemanticServiceFinder,
) *TargetResolve {
	return &TargetResolve{
		services:    services,
		deployments: deployments,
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
		Description: "Resolve a short service name, stack/service, stack name, domain, or description " +
			"across the service catalog (managed and external), deployment history (including failed/init deployments " +
			"absent from the catalog), and open alerts. Call this first whenever the user gives a short or unclear " +
			"service name. If status=ambiguous, ask the user which candidate they mean before scoped reads.",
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

// Execute resolves query deterministically across catalog, deployments, alerts, and optional semantic fallback.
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
	t.matchDeploymentTargets(ctx, query, candidatesByKey)
	t.matchSemanticTargets(ctx, query, candidatesByKey)

	var relatedAlerts []alertSummaryResponse
	if t.alerts != nil {
		relatedAlerts = t.correlateOpenAlerts(ctx, query, candidatesByKey)
	}

	candidates := sortedCandidates(candidatesByKey, targetResolveMaxCandidates)
	status, guidance := classifyTargetResolution(candidates)

	return routing.Response{Payload: targetResolveResponse{
		Query:         query,
		Status:        status,
		Candidates:    candidates,
		RelatedAlerts: relatedAlerts,
		Guidance:      guidance,
	}}, nil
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

func (t *TargetResolve) matchDeploymentTargets(
	ctx context.Context, query string, candidates map[string]*targetCandidate,
) {
	depFilter := deploymentFilterForQuery(query)
	if t.deployments == nil || (len(depFilter.Stacks) == 0 && len(depFilter.DesiredServices) == 0) {
		return
	}
	page, err := t.deployments.List(ctx, depFilter)
	if err != nil {
		return
	}
	for _, dep := range page.Deployments {
		svcName := resolvedServiceFromQuery(query, dep.Stack)
		if svcName == "" {
			continue
		}
		key := candidateKey(dep.Stack, svcName)
		existing, ok := candidates[key]
		if !ok {
			existing = &targetCandidate{
				Stack:       dep.Stack,
				Service:     svcName,
				FullName:    fullServiceName(dep.Stack, svcName, ""),
				InCatalog:   false,
				Managed:     true,
				MatchSource: "deployment",
			}
			candidates[key] = existing
		}
		if existing.LatestDeploymentID == "" {
			existing.LatestDeploymentID = dep.ID
			existing.LatestDeploymentStatus = dep.Status
		}
	}
}

func (t *TargetResolve) matchSemanticTargets(
	ctx context.Context, query string, candidates map[string]*targetCandidate,
) {
	if len(candidates) > 0 || t.semantic == nil {
		return
	}
	semanticMatches, err := t.semantic.FindServices(ctx, query)
	if err != nil {
		return
	}
	for _, svc := range semanticMatches {
		if len(candidates) >= targetResolveMaxCandidates {
			break
		}
		addCatalogCandidate(candidates, svc, "semantic")
	}
}

func (t *TargetResolve) correlateOpenAlerts(
	ctx context.Context,
	query string,
	candidates map[string]*targetCandidate,
) []alertSummaryResponse {
	alerts, err := t.alerts.List(ctx, alertdomain.ListFilter{
		Status: alertdomain.AlertStatusOpen,
		Limit:  targetResolveAlertLimit,
	})
	if err != nil {
		return nil
	}
	qLower := strings.ToLower(query)
	var related []alertSummaryResponse
	for _, alert := range alerts {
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
	if cand.Stack != "" && strings.EqualFold(alert.ResourceID, cand.Stack) {
		return true
	}
	if cand.Stack != "" && cand.Service != "" &&
		strings.EqualFold(alert.ResourceID, cand.Stack+"/"+cand.Service) {
		return true
	}
	if cand.LatestDeploymentID != "" && alert.DeploymentID == cand.LatestDeploymentID {
		return true
	}
	return false
}

func deploymentFilterForQuery(query string) deploymentmodel.ListFilter {
	filter := deploymentmodel.ListFilter{Limit: targetResolveDeploymentLimit}
	if stack, svc, ok := strings.Cut(query, "/"); ok {
		stack = strings.TrimSpace(stack)
		svc = strings.TrimSpace(svc)
		if stack != "" && svc != "" && !strings.Contains(svc, "/") {
			filter.Stacks = []string{stack}
			filter.DesiredServices = []string{svc}
			return filter
		}
	}
	if !strings.ContainsAny(query, " \t\n") {
		filter.DesiredServices = []string{query}
	}
	return filter
}

func resolvedServiceFromQuery(query, stack string) string {
	if s, svc, ok := strings.Cut(query, "/"); ok {
		if strings.EqualFold(strings.TrimSpace(s), stack) {
			return strings.TrimSpace(svc)
		}
		return ""
	}
	if !strings.ContainsAny(query, " \t\n/") {
		return query
	}
	return ""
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

func classifyTargetResolution(candidates []targetCandidate) (string, string) {
	switch len(candidates) {
	case 0:
		return "not_found", "No matching service or deployment target was found."
	case 1:
		c := candidates[0]
		if !c.InCatalog {
			return "unique", fmt.Sprintf("Unique target %s/%s found in deployment history (not in live service catalog). "+
				"Use incident_context_get or deployment_get for details.", c.Stack, c.Service)
		}
		return "unique", fmt.Sprintf("Unique target resolved: stack=%q service=%q full_name=%q.",
			c.Stack, c.Service, c.FullName)
	default:
		return "ambiguous", "Multiple distinct targets match this query. Ask the user which stack/service they mean " +
			"before running scoped reads or mutations, unless the user explicitly asked about all matches " +
			"or a specific incident."
	}
}
