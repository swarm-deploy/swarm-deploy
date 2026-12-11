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
	maxDossierAlerts        = 8
	maxDossierDeployments   = 5
	maxDossierAttempts      = 3
	maxDossierTimelines     = 2
	maxTimelineEvents       = 24
	scopeDeploymentLimit    = 3
	scopeAlertLimit         = 10
	scopeResourceIDCapacity = 2
	timelineTailOffset      = 2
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
	alertsByID, missingAlerts := b.loadAnchorAlerts(ctx, req.AlertIDs)
	deploymentsByID, missingDeployments := b.loadAnchorDeployments(ctx, req.DeploymentIDs)

	stack := strings.TrimSpace(req.Stack)
	service := strings.TrimSpace(req.Service)
	if len(alertsByID) == 0 && len(deploymentsByID) == 0 && (stack != "" || service != "") {
		b.discoverByScope(ctx, stack, service, alertsByID, deploymentsByID)
	}

	missingDeployments = b.correlateLinkedDeployments(ctx, alertsByID, deploymentsByID, missingDeployments)
	b.correlateAlertsForDeployments(ctx, deploymentsByID, alertsByID)

	alerts := sortedAlerts(alertsByID)
	deployments := sortedDeployments(deploymentsByID)
	alertEntries, alertIDs := buildAlertEntries(alerts)
	deploymentEntries, deploymentIDs := buildDeploymentEntries(deployments)
	timelines, timelineErrors := b.buildTimelines(ctx, deployments, req.IncludeTimeline)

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

func (b *Builder) loadAnchorAlerts(ctx context.Context, ids []string) (map[string]alertdomain.Alert, []string) {
	alertsByID := make(map[string]alertdomain.Alert)
	var missing []string
	for _, id := range cleanUniqueIDs(ids, maxDossierAlerts) {
		item, err := b.alerts.Get(ctx, id)
		if err != nil {
			missing = append(missing, id)
			continue
		}
		alertsByID[item.ID] = item
	}
	return alertsByID, missing
}

func (b *Builder) loadAnchorDeployments(
	ctx context.Context, ids []string,
) (map[string]deploymentmodel.Deployment, []string) {
	deploymentsByID := make(map[string]deploymentmodel.Deployment)
	var missing []string
	for _, id := range cleanUniqueIDs(ids, maxDossierDeployments) {
		item, err := b.deployments.Get(ctx, id)
		if err != nil {
			missing = append(missing, id)
			continue
		}
		deploymentsByID[item.ID] = item
	}
	return deploymentsByID, missing
}

func (b *Builder) correlateLinkedDeployments(
	ctx context.Context,
	alertsByID map[string]alertdomain.Alert,
	deploymentsByID map[string]deploymentmodel.Deployment,
	missingDeployments []string,
) []string {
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
	return missingDeployments
}

func (b *Builder) buildTimelines(
	ctx context.Context, deployments []deploymentmodel.Deployment, include bool,
) ([]TimelineSummary, int) {
	if !include || b.timeline == nil {
		return nil, 0
	}
	var timelines []TimelineSummary
	timelineErrors := 0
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
	return timelines, timelineErrors
}

func buildAlertEntries(alerts []alertdomain.Alert) ([]AlertEntry, []string) {
	entries := make([]AlertEntry, 0, len(alerts))
	ids := make([]string, 0, len(alerts))
	for _, a := range alerts {
		entries = append(entries, toAlertEntry(a))
		ids = append(ids, a.ID)
	}
	slices.Sort(ids)
	return entries, ids
}

func buildDeploymentEntries(deployments []deploymentmodel.Deployment) ([]DeploymentEntry, []string) {
	entries := make([]DeploymentEntry, 0, len(deployments))
	ids := make([]string, 0, len(deployments))
	for _, d := range deployments {
		entries = append(entries, toDeploymentEntry(d))
		ids = append(ids, d.ID)
	}
	slices.Sort(ids)
	return entries, ids
}

func (b *Builder) discoverByScope(
	ctx context.Context,
	stack, service string,
	alertsByID map[string]alertdomain.Alert,
	deploymentsByID map[string]deploymentmodel.Deployment,
) {
	b.discoverDeploymentsByScope(ctx, stack, service, deploymentsByID)
	b.discoverAlertsByScope(ctx, stack, service, alertsByID)
}

func (b *Builder) discoverDeploymentsByScope(
	ctx context.Context,
	stack, service string,
	deploymentsByID map[string]deploymentmodel.Deployment,
) {
	depFilter := deploymentmodel.ListFilter{Limit: scopeDeploymentLimit}
	if stack != "" {
		depFilter.Stacks = []string{stack}
	}
	if service != "" {
		depFilter.DesiredServices = []string{service}
	}
	page, err := b.deployments.List(ctx, depFilter)
	if err != nil {
		return
	}
	for _, summary := range page.Deployments {
		if len(deploymentsByID) >= maxDossierDeployments {
			break
		}
		if dep, getErr := b.deployments.Get(ctx, summary.ID); getErr == nil {
			deploymentsByID[dep.ID] = dep
		}
	}
}

func (b *Builder) discoverAlertsByScope(
	ctx context.Context,
	stack, service string,
	alertsByID map[string]alertdomain.Alert,
) {
	resourceIDs := make([]string, 0, scopeResourceIDCapacity)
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
	addAlertResources(seen, alerts)
	addDeploymentResources(seen, deployments)
	return deduplicateResources(seen, requestedStack, requestedService)
}

func addResource(seen map[Resource]struct{}, stack, service string) {
	stack = strings.TrimSpace(stack)
	service = strings.TrimSpace(service)
	if stack == "" && service == "" {
		return
	}
	seen[Resource{Stack: stack, Service: service}] = struct{}{}
}

func addAlertResources(seen map[Resource]struct{}, alerts []alertdomain.Alert) {
	for _, alert := range alerts {
		switch alert.ResourceType {
		case alertdomain.ResourceTypeService:
			s, svc, ok := strings.Cut(alert.ResourceID, "/")
			if ok {
				addResource(seen, s, svc)
			} else {
				addResource(seen, "", alert.ResourceID)
			}
		case alertdomain.ResourceTypeStack:
			addResource(seen, alert.ResourceID, "")
		case alertdomain.ResourceTypeNode, alertdomain.ResourceTypeRepository, alertdomain.ResourceTypeMessenger:
		}
	}
}

func addDeploymentResources(seen map[Resource]struct{}, deployments []deploymentmodel.Deployment) {
	for _, dep := range deployments {
		addedService := false
		for _, attempt := range dep.Attempts {
			for _, svc := range attempt.TargetServices {
				addResource(seen, dep.Stack, svc)
				addedService = true
			}
			for _, job := range attempt.InitJobs {
				if job.ServiceName != "" {
					addResource(seen, dep.Stack, job.ServiceName)
					addedService = true
				}
			}
		}
		if !addedService && dep.Stack != "" {
			addResource(seen, dep.Stack, "")
		}
	}
}

func deduplicateResources(seen map[Resource]struct{}, requestedStack, requestedService string) []Resource {
	stacksWithService := make(map[string]struct{})
	for res := range seen {
		if res.Stack != "" && res.Service != "" {
			stacksWithService[res.Stack] = struct{}{}
		}
	}
	if requestedStack != "" && requestedService != "" {
		if _, hasEvidence := stacksWithService[requestedStack]; !hasEvidence && hasStackEvidence(seen, requestedStack) {
			addResource(seen, requestedStack, requestedService)
			stacksWithService[requestedStack] = struct{}{}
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

func hasStackEvidence(seen map[Resource]struct{}, stack string) bool {
	for res := range seen {
		if res.Stack == stack {
			return true
		}
	}
	return false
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
	for i := len(events) - timelineTailOffset; i >= 1 && len(picked) < limit; i-- {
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
