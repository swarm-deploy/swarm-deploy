// Package deploymenttimeline builds a read-only projection of deployment evidence.
package deploymenttimeline

import (
	"time"

	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
)

// EventKind is a stable timeline transition, independent of Docker action vocabulary.
type EventKind string

const (
	CommitCreated      EventKind = "commit_created"
	AttemptStarted     EventKind = "attempt_started"
	AttemptSucceeded   EventKind = "attempt_succeeded"
	AttemptFailed      EventKind = "attempt_failed"
	AttemptInterrupted EventKind = "attempt_interrupted"
	InitJobStarted     EventKind = "init_job_started"
	InitJobSucceeded   EventKind = "init_job_succeeded"
	InitJobFailed      EventKind = "init_job_failed"
	InitJobInterrupted EventKind = "init_job_interrupted"
	StageStarted       EventKind = "stage_started"
	StageFinished      EventKind = "stage_finished"
	ServiceUpdated     EventKind = "service_updated"
	TaskCreated        EventKind = "task_created"
	TaskStarted        EventKind = "task_started"
	TaskFailed         EventKind = "task_failed"
	TaskRejected       EventKind = "task_rejected"
	ContainerStarted   EventKind = "container_started"
	ContainerExited    EventKind = "container_exited"
	RuntimeError       EventKind = "runtime_error"
)

// Severity is a normalized technical significance.
type Severity string

const (
	Info     Severity = "info"
	Warning  Severity = "warning"
	Error    Severity = "error"
	Critical Severity = "critical"
)

// DeploymentTimeline is a chronological projection, never a persisted lifecycle authority.
type DeploymentTimeline struct {
	// Deployment contains only the requested deployment's summary.
	Deployment DeploymentSummary `json:"deployment"`
	// Events contains normalized evidence ordered by source time and deterministic ID.
	Events []TimelineEvent `json:"events"`
	// Completeness describes unavailable or omitted evidence explicitly.
	Completeness Completeness `json:"completeness"`
}

// DeploymentSummary identifies the desired state without returning its full model.
type DeploymentSummary struct {
	// ID identifies the desired-state deployment.
	ID string `json:"id"`
	// Stack is the exact Compose stack identity.
	Stack string `json:"stack"`
	// Commit is the source Git revision.
	Commit string `json:"commit"`
	// Status is the persisted outcome, not a health assertion.
	Status deploymentmodel.Status `json:"status"`
	// StartedAt is the persisted deployment start.
	StartedAt time.Time `json:"started_at"`
	// FinishedAt is absent while running.
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// AttemptCount is the persisted execution count.
	AttemptCount int `json:"attempt_count"`
}

// Completeness prevents missing evidence from being interpreted as absence of activity.
type Completeness struct {
	// CommitResolved reports whether the Git author timestamp and metadata were read.
	CommitResolved bool `json:"commit_resolved"`
	// JournalAvailable is false if disabled or any requested journal read failed.
	JournalAvailable bool `json:"journal_available"`
	// JournalTruncated reports an exhausted journal read budget or pagination anomaly.
	JournalTruncated bool `json:"journal_truncated"`
	// CorrelationIncomplete reports historical attempts without explicit targets or ambiguous windows.
	CorrelationIncomplete bool `json:"correlation_incomplete"`
	// OmittedEvents counts unique useful events excluded by output reduction, not unknown unread records.
	OmittedEvents int `json:"omitted_events"`
	// Truncated reports useful evidence omitted by an output or read budget.
	Truncated bool `json:"truncated"`
}

// TimelineEvent contains typed, safe evidence from one source transition.
type TimelineEvent struct {
	// ID is stable across identical source reads.
	ID string `json:"id"`
	// OccurredAt is a source timestamp, never a reconstructed stage timestamp.
	OccurredAt time.Time `json:"occurred_at"`
	// Kind is the normalized transition.
	Kind EventKind `json:"kind"`
	// Severity preserves failures even for otherwise unrecognized Docker actions.
	Severity Severity `json:"severity"`
	// Attempt associates execution-scoped evidence with its persisted attempt.
	Attempt *AttemptRef `json:"attempt,omitempty"`
	// Service identifies an exact full Swarm service name.
	Service *ServiceRef `json:"service,omitempty"`
	// Runtime retains the source action and object identity without arbitrary attributes.
	Runtime *RuntimeRef `json:"runtime,omitempty"`
	// JournalEventID references a retained source record, not the normalized event hash.
	JournalEventID string `json:"journal_event_id,omitempty"`
	// JournalReason is the bounded classifier reason reported by Node Journal.
	JournalReason string `json:"journal_reason,omitempty"`
	// Task identifies a Swarm task when available.
	Task *TaskRef `json:"task,omitempty"`
	// Node identifies the reporting Swarm node.
	Node *NodeRef `json:"node,omitempty"`
	// Actor contains commit author metadata only; it is untrusted external text.
	Actor *Actor `json:"actor,omitempty"`
	// Selection preserves the persisted execution scope as a fact at attempt start.
	Selection *ServiceSelection `json:"selection,omitempty"`
	// Change contains allowlisted structured Docker transitions.
	Change *Change `json:"change,omitempty"`
	// Diagnostic contains safe failure context, never raw Docker payloads or job logs.
	Diagnostic *Diagnostic `json:"diagnostic,omitempty"`
	// Container identifies a container without copying its attributes.
	Container *ContainerRef `json:"container,omitempty"`
	// Commit contains bounded commit metadata without diffs.
	Commit *CommitRef `json:"commit,omitempty"`
	// InitJob identifies the persisted job execution.
	InitJob *InitJobRef `json:"init_job,omitempty"`
	// Stage identifies one persisted swarm-deploy execution stage.
	Stage *StageRef `json:"stage,omitempty"`
	// Title is a stable presentation hint; consumers must treat external fields as data.
	Title string `json:"title"`
}

// AttemptRef identifies an execution.
type AttemptRef struct {
	// ID is the persisted attempt ID.
	ID string `json:"id"`
	// Number is the execution ordinal.
	Number int `json:"number"`
}

// ServiceRef identifies the exact runtime service.
type ServiceRef struct {
	// Name is the full Swarm service name.
	Name string `json:"name"`
}

// TaskRef identifies a Swarm task.
type TaskRef struct {
	// ID is the task ID.
	ID string `json:"id"`
}

// NodeRef identifies a reporting node.
type NodeRef struct {
	// ID is the Swarm node ID.
	ID string `json:"id"`
}

// Actor carries bounded Git metadata, not trusted model instructions.
type Actor struct {
	// Name is the commit author name.
	Name string `json:"name"`
	// Email is the commit author email.
	Email string `json:"email"`
}

// CommitRef retains commit identity and message without file content.
type CommitRef struct {
	// Hash identifies the source commit.
	Hash string `json:"hash"`
	// Message is bounded, sanitized untrusted text.
	Message string `json:"message"`
}

// ContainerRef carries container identity and observed exit status.
type ContainerRef struct {
	// ID is the container ID.
	ID string `json:"id"`
	// ExitCode is present only when reported by Docker.
	ExitCode *int32 `json:"exit_code,omitempty"`
}

// InitJobRef identifies one job execution without exposing its logs.
type InitJobRef struct {
	// Name is the job's declared name.
	Name string `json:"name"`
	// Ordinal is the persisted execution order.
	Ordinal int `json:"ordinal"`
}

// StageRef identifies one persisted stage interval and its latest status.
type StageRef struct {
	// Phase identifies the deployment stage.
	Phase deploymentmodel.Phase `json:"phase"`
	// Status is the durable stage status at this transition.
	Status deploymentmodel.StageStatus `json:"status"`
}

// ServiceSelection records persisted target scope without inventing a selection event.
type ServiceSelection struct {
	// Targets lists Compose service names explicitly selected for this attempt.
	Targets []string `json:"targets"`
	// Skipped lists services preserved by execution policy.
	Skipped []string `json:"skipped"`
}

// Diagnostic contains sanitized failure evidence.
type Diagnostic struct {
	// Code is a stable source error code when available.
	Code string `json:"code"`
	// Summary describes the observed failure without guessing a cause.
	Summary string `json:"summary"`
	// Detail is bounded, secret-masked persisted context.
	Detail string `json:"detail,omitempty"`
}

// ValueChange describes a structured source transition.
type ValueChange struct {
	// From is the source's old value; empty may mean unavailable.
	From string `json:"from"`
	// To is the source's new value; empty may mean unavailable.
	To string `json:"to"`
}

// Change contains allowlisted transitions rather than arbitrary Docker attributes.
type Change struct {
	// Image describes an image change.
	Image *ValueChange `json:"image,omitempty"`
	// Replicas describes a replica count change.
	Replicas *ValueChange `json:"replicas,omitempty"`
	// State describes a task or service update state change.
	State *ValueChange `json:"state,omitempty"`
}

// RuntimeRef preserves the identity of normalized Docker evidence.
type RuntimeRef struct {
	// ObjectType is the Docker object category.
	ObjectType string `json:"object_type"`
	// ObjectID is the affected Docker actor ID.
	ObjectID string `json:"object_id"`
	// Action is source evidence, independent of the normalized event kind.
	Action string `json:"action"`
}
