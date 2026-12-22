package incidentdossier

import (
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
)

// Request selects the anchors to correlate into a canonical incident dossier.
type Request struct {
	// AlertIDs lists explicit alert identifiers to load and correlate.
	AlertIDs []string
	// DeploymentIDs lists explicit deployment identifiers to load and correlate.
	DeploymentIDs []string
	// Stack optionally scopes discovery to one Compose stack when IDs are not exhaustive.
	Stack string
	// Service optionally scopes discovery to one Compose service name.
	Service string
	// IncludeTimeline requests bounded chronological timelines for correlated deployments
	// and node journal samples for correlated node_disconnected alerts.
	IncludeTimeline bool
	// AllowNodeJournal permits optional Node Journal queries for node_disconnected alerts
	// according to caller access policy.
	AllowNodeJournal bool
}

// Resource identifies an affected stack or stack/service pair derived from authoritative evidence.
type Resource struct {
	// Stack is the Docker Swarm stack name.
	Stack string `json:"stack"`
	// Service is the service name within the stack, empty when stack-wide.
	Service string `json:"service"`
}

// AlertResolution is the safe persisted resolution summary for an alert.
type AlertResolution struct {
	// Reason is the machine-readable resolution reason.
	Reason alertdomain.ResolutionReason `json:"reason"`
	// Message is the stored resolution detail and is untrusted data.
	Message string `json:"message"`
}

// AlertEntry contains canonical persisted evidence for one incident alert.
type AlertEntry struct {
	// ID uniquely identifies the incident alert.
	ID string `json:"id"`
	// Kind identifies the alert kind.
	Kind alertdomain.AlertKind `json:"kind"`
	// Status is the alert lifecycle state.
	Status alertdomain.AlertStatus `json:"status"`
	// ResourceType identifies the affected resource kind.
	ResourceType alertdomain.ResourceType `json:"resource_type"`
	// ResourceID identifies the affected resource.
	ResourceID string `json:"resource_id"`
	// Context identifies the platform operation for integration alerts.
	Context *AlertContext `json:"context,omitempty"`
	// Title is the short incident summary.
	Title string `json:"title"`
	// Message is the latest stored incident detail and is untrusted data.
	Message string `json:"message"`
	// FailureStage identifies the failing pipeline stage when known.
	FailureStage string `json:"failure_stage,omitempty"`
	// ErrorCode is the stable failure category when known.
	ErrorCode string `json:"error_code,omitempty"`
	// Findings contains accumulated typed diagnostic causes.
	Findings []alertdomain.Finding `json:"findings,omitempty"`
	// DeploymentID links the alert to a persisted deployment when available.
	DeploymentID string `json:"deployment_id,omitempty"`
	// Commit identifies the source Git revision when known.
	Commit string `json:"commit,omitempty"`
	// Occurrences counts correlated failure occurrences.
	Occurrences uint64 `json:"occurrences"`
	// OpenedAt is when the alert was opened.
	OpenedAt time.Time `json:"opened_at"`
	// UpdatedAt is when the alert last changed.
	UpdatedAt time.Time `json:"updated_at"`
	// ResolvedAt is when the alert resolved, if resolved.
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	// Resolution describes how the alert ended, if resolved.
	Resolution *AlertResolution `json:"resolution,omitempty"`
}

// DeploymentEntry contains canonical persisted evidence for one deployment and its key attempts.
type DeploymentEntry struct {
	// ID uniquely identifies the desired-state deployment.
	ID string `json:"id"`
	// Stack identifies the Compose stack.
	Stack string `json:"stack"`
	// Commit identifies the source Git revision.
	Commit string `json:"commit"`
	// Status is the persisted deployment outcome.
	Status deploymentmodel.Status `json:"status"`
	// StartedAt is when execution started.
	StartedAt time.Time `json:"started_at"`
	// FinishedAt is when execution ended, if finished.
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// Phase identifies the failing or terminal stage.
	Phase deploymentmodel.Phase `json:"phase"`
	// ErrorCode is the safe failure category when known.
	ErrorCode string `json:"error_code,omitempty"`
	// ErrorDiagnostic is the bounded, secret-masked failure diagnostic.
	ErrorDiagnostic string `json:"error_diagnostic,omitempty"`
	// ApplyStatus reports Docker apply status independently.
	ApplyStatus deploymentmodel.StageStatus `json:"apply_status"`
	// VerificationStatus reports rollout convergence verification independently.
	VerificationStatus deploymentmodel.StageStatus `json:"verification_status"`
	// AttemptCount is the total number of attempts for this deployment.
	AttemptCount int `json:"attempt_count"`
	// SemanticChanges contains redacted desired-state changes.
	SemanticChanges []deploymentmodel.Change `json:"semantic_changes,omitempty"`
	// Attempts contains bounded newest execution attempts with sanitized diagnostics and init job metadata.
	Attempts []deploymentmodel.Attempt `json:"attempts,omitempty"`
}

// SourceStatus describes whether an authoritative store was checked, succeeded, or failed.
type SourceStatus string

const (
	// SourceStatusOK means every query to the source succeeded (including confirmed not-found lookups).
	SourceStatusOK SourceStatus = "ok"
	// SourceStatusPartial means at least one query succeeded and at least one query failed.
	SourceStatusPartial SourceStatus = "partial"
	// SourceStatusError means every query to the source failed.
	SourceStatusError SourceStatus = "error"
	// SourceStatusUnchecked means the source was not queried for this request.
	SourceStatusUnchecked SourceStatus = "unchecked"
)

// TimelineSummary contains a bounded chronological slice for one correlated deployment.
type TimelineSummary struct {
	// DeploymentID identifies the deployment covered by this timeline.
	DeploymentID string `json:"deployment_id"`
	// Completeness explicitly reports missing Git/Journal evidence or truncation.
	Completeness deploymenttimeline.Completeness `json:"completeness"`
	// TotalEvents is the number of timeline events before dossier reduction.
	TotalEvents int `json:"total_events"`
	// ContainerEventsFound counts correlated container events present before dossier reduction.
	ContainerEventsFound int `json:"container_events_found"`
	// ContainerEventsShown counts correlated container events retained in Events after reduction.
	ContainerEventsShown int `json:"container_events_shown"`
	// Events contains the bounded key chronological events.
	Events []deploymenttimeline.TimelineEvent `json:"events"`
}

// NodeJournalSample contains bounded Node Journal observations near one node_disconnected alert.
type NodeJournalSample struct {
	// AlertID identifies the correlated node_disconnected alert.
	AlertID string `json:"alert_id"`
	// NodeID scopes all events to the affected Swarm node.
	NodeID string `json:"node_id"`
	// From is the inclusive start of the search window.
	From time.Time `json:"from"`
	// To is the inclusive end of the search window, including the recovery grace period.
	To time.Time `json:"to"`
	// Status distinguishes an empty successful read from an unchecked or failed query.
	Status SourceStatus `json:"status"`
	// Truncated indicates additional events beyond the scan or response limit.
	Truncated bool `json:"truncated"`
	// Events contains node and container lifecycle observations and daemon process restarts in chronological order.
	Events []NodeJournalEvent `json:"events"`
}

// NodeJournalEvent is one compact, sanitized lifecycle observation from Node Journal.
type NodeJournalEvent struct {
	// ID supports follow-up with docker_event_get.
	ID string `json:"id"`
	// OccurredAt is the event source timestamp.
	OccurredAt time.Time `json:"occurred_at"`
	// ObjectType distinguishes node and container actions.
	ObjectType string `json:"object_type"`
	// Action is the observed Docker action.
	Action string `json:"action"`
	// StackName is the Compose stack name when known.
	StackName string `json:"stack_name,omitempty"`
	// ServiceName is the full Swarm service name when known.
	ServiceName string `json:"service_name,omitempty"`
	// TaskID identifies an individual Swarm task when available.
	TaskID string `json:"task_id,omitempty"`
	// ExitCode is reported by Docker for container exits.
	ExitCode *int32 `json:"exit_code,omitempty"`
	// Reason is the journal classifier's technical reason.
	Reason string `json:"reason,omitempty"`
}

// Completeness explicitly documents partial or unavailable source reads.
type Completeness struct {
	// AlertsStatus reports whether the alert store was checked, succeeded, partially failed, or errored.
	AlertsStatus SourceStatus `json:"alerts_status"`
	// DeploymentsStatus reports whether the deployment store was checked, succeeded, partially failed, or errored.
	DeploymentsStatus SourceStatus `json:"deployments_status"`
	// AlertsResolved is the number of persisted alerts loaded into the dossier.
	AlertsResolved int `json:"alerts_resolved"`
	// DeploymentsResolved is the number of persisted deployments loaded into the dossier.
	DeploymentsResolved int `json:"deployments_resolved"`
	// MissingAlertIDs lists requested alert IDs confirmed absent from the alert store.
	MissingAlertIDs []string `json:"missing_alert_ids,omitempty"`
	// FailedAlertIDs lists requested alert IDs that failed to load due to store errors.
	FailedAlertIDs []string `json:"failed_alert_ids,omitempty"`
	// MissingDeploymentIDs lists requested or linked deployment IDs confirmed absent from the deployment store.
	MissingDeploymentIDs []string `json:"missing_deployment_ids,omitempty"`
	// FailedDeploymentIDs lists requested or linked deployment IDs that failed to load due to store errors.
	FailedDeploymentIDs []string `json:"failed_deployment_ids,omitempty"`
	// SourceErrors counts non-not-found store read failures encountered during assembly.
	SourceErrors int `json:"source_errors,omitempty"`
	// TimelineRequested reports whether deployment timeline assembly was requested.
	TimelineRequested bool `json:"timeline_requested"`
	// TimelineErrors counts timeline builds that failed or were skipped due to unavailability.
	TimelineErrors int `json:"timeline_errors,omitempty"`
}

// Dossier is a canonical, read-only correlation of incident evidence from authoritative stores.
type Dossier struct {
	// Resources lists affected stacks and services derived deterministically from loaded evidence.
	Resources []Resource `json:"resources"`
	// AlertIDs lists all loaded alert IDs in deterministic sorted order.
	AlertIDs []string `json:"alert_ids"`
	// DeploymentIDs lists all loaded deployment IDs in deterministic sorted order.
	DeploymentIDs []string `json:"deployment_ids"`
	// Alerts contains loaded alert details.
	Alerts []AlertEntry `json:"alerts"`
	// Deployments contains loaded deployment details.
	Deployments []DeploymentEntry `json:"deployments"`
	// Timelines contains bounded deployment timelines when requested and available.
	Timelines []TimelineSummary `json:"timelines,omitempty"`
	// NodeJournal contains bounded lifecycle observations for correlated node_disconnected alerts.
	NodeJournal []NodeJournalSample `json:"node_journal,omitempty"`
	// Completeness documents missing or partial evidence explicitly.
	Completeness Completeness `json:"completeness"`
}
