package incidentdossier

import (
	"context"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
)

const (
	maxDossierAlerts      = 8
	maxDossierDeployments = 5
	maxDossierAttempts    = 3
	maxDossierTimelines   = 2
	maxTimelineEvents     = 24
	scopeDeploymentLimit  = 3
	scopeAlertLimit       = 10
)

// Builder correlates alerts, deployments, and optional timelines into one read-only dossier.
type Builder struct {
	alerts      AlertReader
	deployments DeploymentReader
	timeline    TimelineBuilder // optional
}

// NewBuilder creates a read-only incident dossier builder.
func NewBuilder(alerts AlertReader, deployments DeploymentReader, timeline TimelineBuilder) *Builder {
	return &Builder{alerts: alerts, deployments: deployments, timeline: timeline}
}

// Build assembles a deterministic, bounded dossier from authoritative module stores.
func (b *Builder) Build(ctx context.Context, req Request) (Dossier, error) {
	alertsByID := make(map[string]alertdomain.Alert)
	deploymentsByID := make(map[string]deploymentmodel.Deployment)
	var missingAlerts []string
	var missingDeployments []string

	// 1. Load explicit alert anchors.
	for _, id := range cleanUniqueIDs(req.AlertIDs, maxDossierAlerts) {
		item, err := b.alerts.Get(ctx, id)
		if err != nil {
			missingAlerts = append(missingAlerts, id)
			continue
		}
		alertsByID[item.ID] = item
	}

	// 2. Load explicit deployment anchors.
	for _, id := range cleanUniqueIDs(req.DeploymentIDs, maxDossierDeployments) {
		item, err := b.deployments.Get(ctx, id)
		if err != nil {
			missingDeployments = append(missingDeployments, id)
			continue
		}
		deploymentsByID[item.ID] = item
	}

	// 3. Scope-based discovery when caller specified stack/service without exhaustive IDs.
	stack := strings.TrimSpace(req.Stack)
	service := strings.TrimSpace(req.Service)
	if len(alertsByID) == 0 && len(deploymentsByID) == 0 && (stack != "" || service != "") {
		b.discoverByScope(ctx, stack, service, alertsByID, deploymentsByID)
	}

	// 4. Correlate alert -> linked deployment.
	for _, alert := range sortedAlerts(alertsByID) {
		depID := strings.TrimSpace(alert.DeploymentID)
		if depID == "" || len(deploymentsByID) >= maxDossierDeployments {
			continue
		}
		if _, exists := deploymentsByID[depID]; exists {
			continue
		}
		dep, err := b.deployments.Get(ctx, depID)
		if err != nil {
			if !slices.Contains(missingDeployments, depID) {
				missingDeployments = append(missingDeployments, depID)
			}
			continue
		}
		deploymentsByID[dep.ID] = dep
	}

	// 5. Correlate deployment -> alerts that explicitly reference that deployment_id.
	b.correlateAlertsForDeployments(ctx, deploymentsByID, alertsByID)

	// 6. Build deterministic sorted outputs.
	alerts := sortedAlerts(alertsByID)
	deployments := sortedDeployments(deploymentsByID)

	alertEntries := make([]AlertEntry, 0, len(alerts))
	alertIDs := make([]string, 0, len(alerts))
	for _, a := range alerts {
		alertEntries = append(alertEntries, toAlertEntry(a))
		alertIDs = append(alertIDs, a.ID)
	}
	slices.Sort(alertIDs)

	deploymentEntries := make([]DeploymentEntry, 0, len(deployments))
	deploymentIDs := make([]string, 0, len(deployments))
	for _, d := range deployments {
		deploymentEntries = append(deploymentEntries, toDeploymentEntry(d))
		deploymentIDs = append(deploymentIDs, d.ID)
	}
	slices.Sort(deploymentIDs)

	// 7. Optional bounded deployment timelines (prefer failed/interrupted, newest first).
	var timelines []TimelineSummary
	timelineErrors := 0
	if req.IncludeTimeline && b.timeline != nil {
		for _, dep := range selectTimelineDeployments(deployments, maxDossierTimelines) {
			tl, err := b.timeline.Build(ctx, dep.ID)
			if err != nil {
				timelineErrors++
				continue
			}
			timelines = append(timelines, TimelineSummary{
				DeploymentID: dep.ID,
				Completeness: tl.Completeness,
				Events:       reduceTimelineEvents(tl.Events, maxTimelineEvents),
			})
		}
	}

	slices.Sort(missingAlerts)
	slices.Sort(missingDeployments)

	return Dossier{
		Resources:     extractResources(alerts, deployments, stack, service),
		AlertIDs:      alertIDs,
		DeploymentIDs: deploymentIDs,
		Alerts:        alertEntries,
		Deployments:   deploymentEntries,
		Timelines:     timelines,
		Completeness: Completeness{
			AlertsResolved:       len(alertEntries),
			DeploymentsResolved:  len(deploymentEntries),
			MissingAlertIDs:      missingAlerts,
			MissingDeploymentIDs: missingDeployments,
			TimelineRequested:    req.IncludeTimeline,
			TimelineErrors:       timelineErrors,
		},
	}, nil
}

func (b *Builder) discoverByScope(
	ctx context.Context,
	stack, service string,
	alertsByID map[string]alertdomain.Alert,
	deploymentsByID map[string]deploymentmodel.Deployment,
) {
	// Discover relevant deployments first (includes failed/init deployments absent from catalog).
	depFilter := deploymentmodel.ListFilter{Limit: scopeDeploymentLimit}
	if stack != "" {
		depFilter.Stacks = []string{stack}
	}
	if service != "" {
		depFilter.DesiredServices = []string{service}
	}
	if page, err := b.deployments.List(ctx, depFilter); err == nil {
		for _, summary := range page.Deployments {
			if len(deploymentsByID) >= maxDossierDeployments {
				break
			}
			if dep, getErr := b.deployments.Get(ctx, summary.ID); getErr == nil {
				deploymentsByID[dep.ID] = dep
			}
		}
	}

	// Discover open alerts for exact stack and stack/service identities.
	resourceIDs := make([]string, 0, 2)
	if stack != "" && service != "" {
		resourceIDs = append(resourceIDs, stack+"/"+service)
	}
	if stack != "" {
		resourceIDs = append(resourceIDs, stack)
	}
	for _, resID := range resourceIDs {
		found, err := b.alerts.List(ctx, alertdomain.ListFilter{
			Status:     alertdomain.AlertStatusOpen,
			ResourceID: resID,
			Limit:      scopeAlertLimit,
		})
		if err != nil {
			continue
		}
		for _, item := range found {
			if len(alertsByID) >= maxDossierAlerts {
				break
			}
			alertsByID[item.ID] = item
		}
	}
}

func (b *Builder) correlateAlertsForDeployments(
	ctx context.Context,
	deploymentsByID map[string]deploymentmodel.Deployment,
	alertsByID map[string]alertdomain.Alert,
) {
	if len(deploymentsByID) == 0 || len(alertsByID) >= maxDossierAlerts {
		return
	}
	checkedStacks := make(map[string]struct{}, len(deploymentsByID))
	for _, dep := range deploymentsByID {
		if dep.Stack == "" {
			continue
		}
		if _, done := checkedStacks[dep.Stack]; done {
			continue
		}
		checkedStacks[dep.Stack] = struct{}{}
		candidates, err := b.alerts.List(ctx, alertdomain.ListFilter{
			ResourceID: dep.Stack,
			Limit:      scopeAlertLimit,
		})
		if err != nil {
			continue
		}
		for _, alert := range candidates {
			if len(alertsByID) >= maxDossierAlerts {
				break
			}
			if alert.DeploymentID == "" {
				continue
			}
			if _, linked := deploymentsByID[alert.DeploymentID]; linked {
				alertsByID[alert.ID] = alert
			}
		}
	}
}

func extractResources(
	alerts []alertdomain.Alert,
	deployments []deploymentmodel.Deployment,
	requestedStack, requestedService string,
) []Resource {
	seen := make(map[Resource]struct{})
	add := func(stack, service string) {
		stack = strings.TrimSpace(stack)
		service = strings.TrimSpace(service)
		if stack == "" && service == "" {
			return
		}
		seen[Resource{Stack: stack, Service: service}] = struct{}{}
	}

	for _, alert := range alerts {
		switch alert.ResourceType {
		case alertdomain.ResourceTypeService:
			s, svc, ok := strings.Cut(alert.ResourceID, "/")
			if ok {
				add(s, svc)
			} else {
				add("", alert.ResourceID)
			}
		case alertdomain.ResourceTypeStack:
			add(alert.ResourceID, "")
		}
	}

	for _, dep := range deployments {
		addedService := false
		for _, attempt := range dep.Attempts {
			for _, svc := range attempt.TargetServices {
				add(dep.Stack, svc)
				addedService = true
			}
			for _, job := range attempt.InitJobs {
				if job.ServiceName != "" {
					add(dep.Stack, job.ServiceName)
					addedService = true
				}
			}
		}
		if !addedService && dep.Stack != "" {
			add(dep.Stack, "")
		}
	}

	// If we have specific stack/service entries for a stack, drop redundant bare stack-only entries.
	stacksWithService := make(map[string]struct{})
	for res := range seen {
		if res.Stack != "" && res.Service != "" {
			stacksWithService[res.Stack] = struct{}{}
		}
	}
	if requestedStack != "" && requestedService != "" {
		if _, hasEvidence := stacksWithService[requestedStack]; !hasEvidence {
			// Preserve requested service when deployment/alert evidence exists for that stack.
			for res := range seen {
				if res.Stack == requestedStack {
					add(requestedStack, requestedService)
					stacksWithService[requestedStack] = struct{}{}
					break
				}
			}
		}
	}

	result := make([]Resource, 0, len(seen))
	for res := range seen {
		if res.Service == "" {
			if _, hasSpecific := stacksWithService[res.Stack]; hasSpecific {
				continue
			}
		}
		result = append(result, res)
	}
	slices.SortFunc(result, func(a, b Resource) int {
		if c := strings.Compare(a.Stack, b.Stack); c != 0 {
			return c
		}
		return strings.Compare(a.Service, b.Service)
	})
	return result
}

func selectTimelineDeployments(deployments []deploymentmodel.Deployment, limit int) []deploymentmodel.Deployment {
	if len(deployments) <= limit {
		return deployments
	}
	ranked := slices.Clone(deployments)
	slices.SortFunc(ranked, func(a, b deploymentmodel.Deployment) int {
		aFail := isFailureStatus(a.Status)
		bFail := isFailureStatus(b.Status)
		if aFail != bFail {
			if aFail {
				return -1
			}
			return 1
		}
		if !a.StartedAt.Equal(b.StartedAt) {
			if a.StartedAt.After(b.StartedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return ranked[:limit]
}

func isFailureStatus(status deploymentmodel.Status) bool {
	return status == deploymentmodel.Failed || status == deploymentmodel.Interrupted
}

func reduceTimelineEvents(events []deploymenttimeline.TimelineEvent, limit int) []deploymenttimeline.TimelineEvent {
	if len(events) <= limit {
		return events
	}
	// Preserve first event, all error/critical/warning events, and the tail up to limit.
	selected := make([]deploymenttimeline.TimelineEvent, 0, limit)
	picked := make(map[int]struct{}, limit)
	addIdx := func(idx int) {
		if len(picked) >= limit {
			return
		}
		picked[idx] = struct{}{}
	}
	addIdx(0)
	addIdx(len(events) - 1)
	for i, ev := range events {
		if ev.Severity == deploymenttimeline.Critical || ev.Severity == deploymenttimeline.Error ||
			ev.Severity == deploymenttimeline.Warning {
			addIdx(i)
		}
	}
	for i := len(events) - 2; i >= 1 && len(picked) < limit; i-- {
		addIdx(i)
	}
	for i, ev := range events {
		if _, ok := picked[i]; ok {
			selected = append(selected, ev)
		}
	}
	return selected
}

func toAlertEntry(alert alertdomain.Alert) AlertEntry {
	entry := AlertEntry{
		ID: alert.ID, Kind: alert.Kind, Status: alert.Status, ResourceType: alert.ResourceType,
		ResourceID: alert.ResourceID, Title: alert.Title, Message: alert.Message,
		FailureStage: alert.FailureStage, ErrorCode: alert.ErrorCode, Findings: alert.Findings,
		DeploymentID: alert.DeploymentID, Commit: alert.Commit, Occurrences: alert.Occurrences,
		OpenedAt: alert.OpenedAt, UpdatedAt: alert.UpdatedAt, ResolvedAt: alert.ResolvedAt,
	}
	if alert.Resolution != nil {
		entry.Resolution = &AlertResolution{Reason: alert.Resolution.Reason, Message: alert.Resolution.Message}
	}
	return entry
}

func toDeploymentEntry(dep deploymentmodel.Deployment) DeploymentEntry {
	attempts := dep.Attempts
	if len(attempts) > maxDossierAttempts {
		attempts = attempts[:maxDossierAttempts]
	}
	return DeploymentEntry{
		ID: dep.ID, Stack: dep.Stack, Commit: dep.Commit, Status: dep.Status,
		StartedAt: dep.StartedAt, FinishedAt: dep.FinishedAt, Phase: dep.Phase,
		ErrorCode: dep.ErrorCode, ErrorDiagnostic: dep.ErrorDiagnostic,
		ApplyStatus: dep.ApplyStatus, VerificationStatus: dep.VerificationStatus,
		AttemptCount: dep.AttemptCount, SemanticChanges: dep.Changes, Attempts: attempts,
	}
}

func cleanUniqueIDs(ids []string, limit int) []string {
	out := make([]string, 0, min(len(ids), limit))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func sortedAlerts(m map[string]alertdomain.Alert) []alertdomain.Alert {
	items := make([]alertdomain.Alert, 0, len(m))
	for _, item := range m {
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b alertdomain.Alert) int {
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			if a.UpdatedAt.After(b.UpdatedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return items
}

func sortedDeployments(m map[string]deploymentmodel.Deployment) []deploymentmodel.Deployment {
	items := make([]deploymentmodel.Deployment, 0, len(m))
	for _, item := range m {
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b deploymentmodel.Deployment) int {
		if !a.StartedAt.Equal(b.StartedAt) {
			if a.StartedAt.After(b.StartedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return items
}
