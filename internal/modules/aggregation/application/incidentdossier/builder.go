package incidentdossier

import (
	"context"
	"errors"
	"fmt"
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
	scopeServiceAlertLimit  = 50
	scopeResourceIDCapacity = 2
	timelineTailOffset      = 2
)

// Builder correlates alerts, deployments, optional timelines, and optional node journal samples into one dossier.
type Builder struct {
	alerts      AlertReader
	deployments DeploymentReader
	timeline    TimelineBuilder // optional
	nodeEvents  NodeEventReader // optional
}

type sourceCounter struct {
	succeeded int
	failed    int
	errs      []error
}

func (c *sourceCounter) recordOK() {
	c.succeeded++
}

func (c *sourceCounter) recordErr(err error) {
	c.failed++
	if err != nil {
		c.errs = append(c.errs, err)
	}
}

func (c *sourceCounter) status() SourceStatus {
	switch {
	case c.succeeded == 0 && c.failed == 0:
		return SourceStatusUnchecked
	case c.failed == 0:
		return SourceStatusOK
	case c.succeeded == 0:
		return SourceStatusError
	default:
		return SourceStatusPartial
	}
}

type buildState struct {
	alertsByID         map[string]alertdomain.Alert
	deploymentsByID    map[string]deploymentmodel.Deployment
	missingAlerts      []string
	failedAlerts       []string
	missingDeployments []string
	failedDeployments  []string
	alertsSource       sourceCounter
	deploymentsSource  sourceCounter
}

func newBuildState() *buildState {
	return &buildState{
		alertsByID:      make(map[string]alertdomain.Alert),
		deploymentsByID: make(map[string]deploymentmodel.Deployment),
	}
}

func (s *buildState) totalFailureErr() error {
	if s.alertsSource.succeeded > 0 || s.deploymentsSource.succeeded > 0 {
		return nil
	}
	if s.alertsSource.failed == 0 && s.deploymentsSource.failed == 0 {
		return nil
	}
	allErrs := make([]error, 0, len(s.alertsSource.errs)+len(s.deploymentsSource.errs))
	allErrs = append(allErrs, s.alertsSource.errs...)
	allErrs = append(allErrs, s.deploymentsSource.errs...)
	return fmt.Errorf("read incident sources: %w", errors.Join(allErrs...))
}

// NewBuilder creates a read-only incident dossier builder.
func NewBuilder(
	alerts AlertReader,
	deployments DeploymentReader,
	timeline TimelineBuilder,
	nodeEvents NodeEventReader,
) *Builder {
	return &Builder{alerts: alerts, deployments: deployments, timeline: timeline, nodeEvents: nodeEvents}
}

// Build assembles a deterministic, bounded dossier from authoritative module stores.
func (b *Builder) Build(ctx context.Context, req Request) (Dossier, error) {
	state := newBuildState()
	b.loadAnchorAlerts(ctx, req.AlertIDs, state)
	b.loadAnchorDeployments(ctx, req.DeploymentIDs, state)

	stack := strings.TrimSpace(req.Stack)
	service := strings.TrimSpace(req.Service)
	scopeDiscovery := len(req.AlertIDs) == 0 && len(req.DeploymentIDs) == 0 && (stack != "" || service != "")
	if scopeDiscovery {
		b.discoverAlertsByScope(ctx, stack, service, state)
		b.correlateLinkedDeployments(ctx, state, scopeDiscovery, service)
		b.discoverDeploymentsByScope(ctx, stack, service, state)
	} else {
		b.correlateLinkedDeployments(ctx, state, false, "")
	}
	b.correlateAlertsForDeployments(ctx, state)

	if err := state.totalFailureErr(); err != nil {
		return Dossier{}, err
	}

	alerts := sortedAlerts(state.alertsByID)
	deployments := sortedDeployments(state.deploymentsByID)
	alertEntries, alertIDs := buildAlertEntries(alerts)
	deploymentEntries, deploymentIDs := buildDeploymentEntries(deployments)
	timelines, timelineErrors := b.buildTimelines(ctx, deployments, req.IncludeTimeline)
	nodeJournal := b.buildNodeJournal(ctx, alertEntries, req.IncludeTimeline, req.AllowNodeJournal)

	slices.Sort(state.missingAlerts)
	slices.Sort(state.failedAlerts)
	slices.Sort(state.missingDeployments)
	slices.Sort(state.failedDeployments)

	return Dossier{
		Resources:     extractResources(alerts, deployments, stack, service),
		AlertIDs:      alertIDs,
		DeploymentIDs: deploymentIDs,
		Alerts:        alertEntries,
		Deployments:   deploymentEntries,
		Timelines:     timelines,
		NodeJournal:   nodeJournal,
		Completeness: Completeness{
			AlertsStatus:         state.alertsSource.status(),
			DeploymentsStatus:    state.deploymentsSource.status(),
			AlertsResolved:       len(alertEntries),
			DeploymentsResolved:  len(deploymentEntries),
			MissingAlertIDs:      state.missingAlerts,
			FailedAlertIDs:       state.failedAlerts,
			MissingDeploymentIDs: state.missingDeployments,
			FailedDeploymentIDs:  state.failedDeployments,
			SourceErrors:         state.alertsSource.failed + state.deploymentsSource.failed,
			TimelineRequested:    req.IncludeTimeline,
			TimelineErrors:       timelineErrors,
		},
	}, nil
}

func (b *Builder) loadAnchorAlerts(ctx context.Context, ids []string, state *buildState) {
	for _, id := range cleanUniqueIDs(ids, maxDossierAlerts) {
		item, err := b.alerts.Get(ctx, id)
		if err != nil {
			if errors.Is(err, alertdomain.ErrAlertNotFound) {
				state.alertsSource.recordOK()
				state.missingAlerts = append(state.missingAlerts, id)
			} else {
				state.alertsSource.recordErr(err)
				state.failedAlerts = append(state.failedAlerts, id)
			}
			continue
		}
		state.alertsSource.recordOK()
		state.alertsByID[item.ID] = item
	}
}

func (b *Builder) loadAnchorDeployments(ctx context.Context, ids []string, state *buildState) {
	for _, id := range cleanUniqueIDs(ids, maxDossierDeployments) {
		item, err := b.deployments.Get(ctx, id)
		if err != nil {
			if errors.Is(err, deploymentmodel.ErrNotFound) {
				state.deploymentsSource.recordOK()
				state.missingDeployments = append(state.missingDeployments, id)
			} else {
				state.deploymentsSource.recordErr(err)
				state.failedDeployments = append(state.failedDeployments, id)
			}
			continue
		}
		state.deploymentsSource.recordOK()
		state.deploymentsByID[item.ID] = item
	}
}

func (b *Builder) correlateLinkedDeployments(
	ctx context.Context,
	state *buildState,
	scopeDiscovery bool,
	requestedService string,
) {
	for _, alert := range sortedAlerts(state.alertsByID) {
		depID := strings.TrimSpace(alert.DeploymentID)
		if depID == "" || len(state.deploymentsByID) >= maxDossierDeployments {
			continue
		}
		if existing, exists := state.deploymentsByID[depID]; exists {
			if shouldSkipScopedStackAlert(scopeDiscovery, requestedService, alert, existing) {
				delete(state.alertsByID, alert.ID)
			}
			continue
		}
		dep, err := b.deployments.Get(ctx, depID)
		if err != nil {
			recordLinkedDeploymentError(state, depID, err)
			continue
		}
		state.deploymentsSource.recordOK()
		if shouldSkipScopedStackAlert(scopeDiscovery, requestedService, alert, dep) {
			delete(state.alertsByID, alert.ID)
			continue
		}
		state.deploymentsByID[dep.ID] = dep
	}
}

func recordLinkedDeploymentError(state *buildState, depID string, err error) {
	if errors.Is(err, deploymentmodel.ErrNotFound) {
		state.deploymentsSource.recordOK()
		if !slices.Contains(state.missingDeployments, depID) {
			state.missingDeployments = append(state.missingDeployments, depID)
		}
		return
	}
	state.deploymentsSource.recordErr(err)
	if !slices.Contains(state.failedDeployments, depID) {
		state.failedDeployments = append(state.failedDeployments, depID)
	}
}

func shouldSkipScopedStackAlert(
	scopeDiscovery bool,
	requestedService string,
	alert alertdomain.Alert,
	dep deploymentmodel.Deployment,
) bool {
	if !scopeDiscovery || requestedService == "" || alert.ResourceType != alertdomain.ResourceTypeStack {
		return false
	}
	return deploymentTargetsOtherServiceOnly(dep, requestedService)
}

func deploymentTargetsOtherServiceOnly(dep deploymentmodel.Deployment, service string) bool {
	hasAnyTarget := false
	for _, attempt := range dep.Attempts {
		for _, target := range attempt.TargetServices {
			hasAnyTarget = true
			if target == service {
				return false
			}
		}
		for _, job := range attempt.InitJobs {
			if job.ServiceName != "" {
				hasAnyTarget = true
				if job.ServiceName == service {
					return false
				}
			}
		}
	}
	return hasAnyTarget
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
		foundContainers := countContainerTimelineEvents(tl.Events)
		reduced := reduceTimelineEvents(tl.Events, maxTimelineEvents)
		shownContainers := countContainerTimelineEvents(reduced)
		completeness := tl.Completeness
		if dropped := len(tl.Events) - len(reduced); dropped > 0 {
			completeness.OmittedEvents += dropped
			completeness.Truncated = true
		}
		timelines = append(timelines, TimelineSummary{
			DeploymentID:         dep.ID,
			Completeness:         completeness,
			TotalEvents:          len(tl.Events),
			ContainerEventsFound: foundContainers,
			ContainerEventsShown: shownContainers,
			Events:               reduced,
		})
	}
	return timelines, timelineErrors
}

func countContainerTimelineEvents(events []deploymenttimeline.TimelineEvent) int {
	count := 0
	for _, ev := range events {
		if ev.Kind == deploymenttimeline.ContainerStarted ||
			ev.Kind == deploymenttimeline.ContainerExited ||
			(ev.Runtime != nil && ev.Runtime.ObjectType == "container") {
			count++
		}
	}
	return count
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

func (b *Builder) discoverDeploymentsByScope(
	ctx context.Context,
	stack, service string,
	state *buildState,
) {
	depFilter := deploymentmodel.ListFilter{Limit: scopeDeploymentLimit}
	if stack != "" {
		depFilter.Stacks = []string{stack}
	}
	if service != "" {
		depFilter.Services = []string{service}
	}
	page, err := b.deployments.List(ctx, depFilter)
	if err != nil {
		state.deploymentsSource.recordErr(err)
		return
	}
	state.deploymentsSource.recordOK()
	b.loadDeploymentSummaries(ctx, page.Deployments, state, nil)

	if service == "" || len(state.deploymentsByID) > 0 {
		return
	}
	// Pre-target failures can occur before an Attempt records TargetServices.
	preTargetFilter := deploymentmodel.ListFilter{
		Stacks:          depFilter.Stacks,
		DesiredServices: []string{service},
		Status:          deploymentmodel.Failed,
		Limit:           scopeDeploymentLimit,
	}
	fallbackPage, fallbackErr := b.deployments.List(ctx, preTargetFilter)
	if fallbackErr != nil {
		state.deploymentsSource.recordErr(fallbackErr)
		return
	}
	state.deploymentsSource.recordOK()
	b.loadDeploymentSummaries(ctx, fallbackPage.Deployments, state, func(dep deploymentmodel.Deployment) bool {
		return !deploymentTargetsOtherServiceOnly(dep, service)
	})
}

func (b *Builder) loadDeploymentSummaries(
	ctx context.Context,
	summaries []deploymentmodel.DeploymentSummary,
	state *buildState,
	accept func(deploymentmodel.Deployment) bool,
) {
	for _, summary := range summaries {
		if len(state.deploymentsByID) >= maxDossierDeployments {
			break
		}
		if _, exists := state.deploymentsByID[summary.ID]; exists {
			continue
		}
		dep, getErr := b.deployments.Get(ctx, summary.ID)
		if getErr != nil {
			recordLinkedDeploymentError(state, summary.ID, getErr)
			continue
		}
		state.deploymentsSource.recordOK()
		if accept != nil && !accept(dep) {
			continue
		}
		state.deploymentsByID[dep.ID] = dep
	}
}

func (b *Builder) discoverAlertsByScope(
	ctx context.Context,
	stack, service string,
	state *buildState,
) {
	if stack == "" {
		b.discoverServiceAlertsWithoutStack(ctx, service, state)
		return
	}

	filters := make([]alertdomain.ListFilter, 0, scopeResourceIDCapacity)
	if service != "" {
		filters = append(filters, alertdomain.ListFilter{
			ResourceType: alertdomain.ResourceTypeService, ResourceID: stack + "/" + service,
		})
	}
	filters = append(filters, alertdomain.ListFilter{ResourceType: alertdomain.ResourceTypeStack, ResourceID: stack})
	for _, filter := range filters {
		filter.Status = alertdomain.AlertStatusOpen
		filter.Limit = scopeAlertLimit
		found, err := b.alerts.List(ctx, filter)
		if err != nil {
			state.alertsSource.recordErr(err)
			continue
		}
		state.alertsSource.recordOK()
		addBoundedAlerts(state.alertsByID, found)
	}
}

func (b *Builder) discoverServiceAlertsWithoutStack(
	ctx context.Context,
	service string,
	state *buildState,
) {
	found, err := b.alerts.List(ctx, alertdomain.ListFilter{
		Status:       alertdomain.AlertStatusOpen,
		ResourceType: alertdomain.ResourceTypeService,
		Limit:        scopeServiceAlertLimit,
	})
	if err != nil {
		state.alertsSource.recordErr(err)
		return
	}
	state.alertsSource.recordOK()
	for _, item := range found {
		if len(state.alertsByID) >= maxDossierAlerts {
			break
		}
		if alertMatchesServiceName(item.ResourceID, service) {
			state.alertsByID[item.ID] = item
		}
	}
}

func addBoundedAlerts(target map[string]alertdomain.Alert, items []alertdomain.Alert) {
	for _, item := range items {
		if len(target) >= maxDossierAlerts {
			break
		}
		target[item.ID] = item
	}
}

func alertMatchesServiceName(resourceID, service string) bool {
	if resourceID == service {
		return true
	}
	_, svc, ok := strings.Cut(resourceID, "/")
	return ok && svc == service
}

func (b *Builder) correlateAlertsForDeployments(ctx context.Context, state *buildState) {
	if len(state.deploymentsByID) == 0 || len(state.alertsByID) >= maxDossierAlerts {
		return
	}
	checkedStacks := make(map[string]struct{}, len(state.deploymentsByID))
	for _, dep := range state.deploymentsByID {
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
			state.alertsSource.recordErr(err)
			continue
		}
		state.alertsSource.recordOK()
		for _, alert := range candidates {
			if len(state.alertsByID) >= maxDossierAlerts {
				break
			}
			if alert.DeploymentID == "" {
				continue
			}
			if _, linked := state.deploymentsByID[alert.DeploymentID]; linked {
				state.alertsByID[alert.ID] = alert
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
		Context: ContextForAlert(alert.Kind),
		ID:      alert.ID, Kind: alert.Kind, Status: alert.Status, ResourceType: alert.ResourceType,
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
