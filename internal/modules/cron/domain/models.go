package domain

import "time"

// ListJobsResult holds Cron Controller list jobs result data.
type ListJobsResult struct {
	// Jobs records discovered jobs, including historical job identities.
	Jobs []Job `json:"jobs"`
	// LastReconcileAt records time of the last successful scheduler reconcile.
	LastReconcileAt *time.Time `json:"last_reconcile_at,omitempty"`
}

// Job holds Cron Controller job data.
type Job struct {
	// JobID records stable controller job identifier.
	JobID string `json:"job_id"`
	// ServiceName records swarm service name.
	ServiceName string `json:"service_name"`
	// StackName records swarm stack name.
	StackName string `json:"stack_name"`
	// CurrentServiceID records last bound Swarm service identity.
	CurrentServiceID string `json:"current_service_id"`
	// ServiceExists records whether the service is currently present.
	ServiceExists bool `json:"service_exists"`
	// Active records whether the service has an active schedule.
	Active bool `json:"active"`
	// ScheduleExpr records configured schedule expression.
	ScheduleExpr string `json:"schedule_expr"`
	// EffectiveTZ records resolved schedule timezone.
	EffectiveTZ string `json:"effective_tz"`
	// NextDueAt records next saved occurrence.
	NextDueAt *time.Time `json:"next_due_at,omitempty"`
	// NextDueTimes records up to three upcoming occurrences starting with the next saved occurrence.
	NextDueTimes []time.Time `json:"next_due_times"`
	// SpecError records stable spec validation error.
	SpecError string `json:"spec_error"`
	// MappingError records stable artifact rule validation error.
	MappingError string `json:"mapping_error"`
	// Blocked records whether the job is currently blocked.
	Blocked bool `json:"blocked"`
	// BlockReason records stable admission block reason.
	BlockReason string `json:"block_reason"`
	// BlockingRunID records run currently holding the slot, when applicable.
	BlockingRunID string `json:"blocking_run_id"`
	// LastRun records most recently created run.
	LastRun *Run `json:"last_run,omitempty"`
	// LastSuccessRun records most recent successful run.
	LastSuccessRun *Run `json:"last_success_run,omitempty"`
	// ObservedVersion records version seen during discovery.
	ObservedVersion *uint64 `json:"observed_version,omitempty"`
	// LastReconcileAt records time of the last successful scheduler reconcile.
	LastReconcileAt *time.Time `json:"last_reconcile_at,omitempty"`
}

// Run holds Cron Controller run data.
type Run struct {
	// RunID records stable run identifier.
	RunID string `json:"run_id"`
	// JobID records owning job identifier.
	JobID string `json:"job_id"`
	// ServiceID records swarm service incarnation targeted by this run.
	ServiceID string `json:"service_id"`
	// SpecSummary records allowlisted launch specification, when saved.
	SpecSummary *SpecSummary `json:"spec_summary,omitempty"`
	// ScheduleExpr records schedule expression at launch.
	ScheduleExpr string `json:"schedule_expr"`
	// EffectiveTZ records resolved timezone at launch.
	EffectiveTZ string `json:"effective_tz"`
	// TriggerSource records source of the launch.
	TriggerSource string `json:"trigger_source"`
	// Actor records operator who requested a manual operation.
	Actor string `json:"actor"`
	// RerunOf records source run identifier for a rerun.
	RerunOf string `json:"rerun_of"`
	// Stage records durable execution stage.
	Stage string `json:"stage"`
	// Status records execution outcome.
	Status string `json:"status"`
	// Reason records stable execution outcome reason.
	Reason string `json:"reason"`
	// HoldsSlot records whether the run owns the job slot.
	HoldsSlot bool `json:"holds_slot"`
	// BlockingRunID records slot owner that prevented launch, when applicable.
	BlockingRunID string `json:"blocking_run_id"`
	// CollectionStatus records artifact collection status, independent of execution.
	CollectionStatus string `json:"collection_status"`
	// CollectionReason records stable artifact collection diagnostic.
	CollectionReason string `json:"collection_reason"`
	// ScheduledAt records scheduled occurrence for scheduler-triggered runs.
	ScheduledAt *time.Time `json:"scheduled_at,omitempty"`
	// StartedAt records time when launch was acknowledged or confirmed.
	StartedAt *time.Time `json:"started_at,omitempty"`
	// FinishedAt records time when execution finished, if known.
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// CreatedAt records time when the run was recorded.
	CreatedAt *time.Time `json:"created_at,omitempty"`
	// UpdatedAt records latest execution state update.
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// SpecSummary holds Cron Controller spec summary data.
type SpecSummary struct {
	// ServiceID records swarm service identity.
	ServiceID string `json:"service_id"`
	// ServiceVersion records observed optimistic service version.
	ServiceVersion uint64 `json:"service_version"`
	// Image records normalized image reference.
	Image string `json:"image"`
	// ImageDigest records immutable image digest, when present.
	ImageDigest string `json:"image_digest"`
	// Mode records scheduling mode.
	Mode string `json:"mode"`
	// Replicas records desired replica count, when defined.
	Replicas *uint64 `json:"replicas,omitempty"`
	// RestartPolicyCondition records configured restart condition.
	RestartPolicyCondition string `json:"restart_policy_condition"`
	// UpdateFailureAction records configured update failure action.
	UpdateFailureAction string `json:"update_failure_action"`
	// Schedule records validated schedule expression.
	Schedule string `json:"schedule"`
	// EffectiveTZ records resolved timezone.
	EffectiveTZ string `json:"effective_tz"`
	// RulesSource records rule source, or unknown while image rules are unresolved.
	RulesSource string `json:"rules_source"`
	// OutputFields records redacted output field names.
	OutputFields []string `json:"output_fields"`
	// EnvCount records number of environment entries.
	EnvCount int64 `json:"env_count"`
	// ArgsCount records number of arguments.
	ArgsCount int64 `json:"args_count"`
	// MountsCount records number of mounts.
	MountsCount int64 `json:"mounts_count"`
	// SecretsCount records number of secret references.
	SecretsCount int64 `json:"secrets_count"`
	// ConfigsCount records number of config references.
	ConfigsCount int64 `json:"configs_count"`
}

// ListRunsResult holds Cron Controller list runs result data.
type ListRunsResult struct {
	// Runs records matching runs in descending creation order.
	Runs []Run `json:"runs"`
	// NextCursor records cursor for the next page, if any.
	NextCursor string `json:"next_cursor"`
	// ScheduleGaps records gaps in the selected schedules before applying the output field filter.
	ScheduleGaps []ScheduleGap `json:"schedule_gaps"`
	// Coverage records observation coverage before applying the output field filter.
	Coverage *Coverage `json:"coverage,omitempty"`
	// LastReconcileAt records time of the last successful scheduler reconcile.
	LastReconcileAt *time.Time `json:"last_reconcile_at,omitempty"`
}

// ScheduleGap holds Cron Controller schedule gap data.
type ScheduleGap struct {
	// JobID records owning job identifier.
	JobID string `json:"job_id"`
	// From records first omitted occurrence or start of discontinued scheduling.
	From *time.Time `json:"from,omitempty"`
	// To records last omitted occurrence or end of discontinued scheduling.
	To *time.Time `json:"to,omitempty"`
	// Count records number of omitted occurrences, when known.
	Count *int64 `json:"count,omitempty"`
	// Reason records stable gap reason.
	Reason string `json:"reason"`
}

// Coverage holds Cron Controller coverage data.
type Coverage struct {
	// IncompleteObservations records number of runs with uncertain execution or incomplete collection.
	IncompleteObservations int64 `json:"incomplete_observations"`
	// UnmappedJobs records number of selected jobs with rule or service mapping errors.
	UnmappedJobs int64 `json:"unmapped_jobs"`
	// PendingCollections records number of runs awaiting collection.
	PendingCollections int64 `json:"pending_collections"`
	// LastIncompleteAt records latest timestamp among incomplete run observations and schedule gaps.
	LastIncompleteAt *time.Time `json:"last_incomplete_at,omitempty"`
}

// RunDetails holds Cron Controller run details data.
type RunDetails struct {
	// Run records requested execution record.
	Run *Run `json:"run,omitempty"`
	// Tasks records tasks attributed to this run.
	Tasks []RunTask `json:"tasks"`
	// Reruns records runs launched from this run.
	Reruns []Run `json:"reruns"`
	// OriginalRun records original run for a rerun, if present.
	OriginalRun *Run `json:"original_run,omitempty"`
	// Artifacts records first page of safe artifacts.
	Artifacts []Artifact `json:"artifacts"`
	// ArtifactsNextCursor records cursor for the next artifact page.
	ArtifactsNextCursor string `json:"artifacts_next_cursor"`
	// CanResolve records whether live evidence allows manual slot resolution.
	CanResolve bool `json:"can_resolve"`
	// ResolveBlockReason records stable reason resolution is unavailable.
	ResolveBlockReason string `json:"resolve_block_reason"`
	// CurrentServiceID records current service identifier or removed target for resolution.
	CurrentServiceID string `json:"current_service_id"`
	// CurrentServiceVersion records current observed service version when available.
	CurrentServiceVersion *uint64 `json:"current_service_version,omitempty"`
	// ServiceRemoved records whether the service has been removed.
	ServiceRemoved bool `json:"service_removed"`
	// SlotHeld records whether this run currently holds the execution slot.
	SlotHeld bool `json:"slot_held"`
	// LastReconcileAt records time of the last successful scheduler reconcile.
	LastReconcileAt *time.Time `json:"last_reconcile_at,omitempty"`
}

// RunTask holds Cron Controller run task data.
type RunTask struct {
	// TaskID records swarm task identifier.
	TaskID string `json:"task_id"`
	// RunID records owning run identifier.
	RunID string `json:"run_id"`
	// Slot records swarm replica slot.
	Slot int64 `json:"slot"`
	// DesiredState records last desired task state.
	DesiredState string `json:"desired_state"`
	// State records last observed task state.
	State string `json:"state"`
	// NodeID records assigned Swarm node.
	NodeID string `json:"node_id"`
	// NodeOS records worker operating system.
	NodeOS string `json:"node_os"`
	// NodeArch records worker architecture.
	NodeArch string `json:"node_arch"`
	// Image records normalized image reference.
	Image string `json:"image"`
	// ImageDigest records saved immutable image digest.
	ImageDigest string `json:"image_digest"`
	// ExitCode records exit code, when a container was observed.
	ExitCode *int64 `json:"exit_code,omitempty"`
	// ErrorMessage records sanitized task outcome code.
	ErrorMessage string `json:"error_message"`
	// CreatedAt records swarm task creation time.
	CreatedAt *time.Time `json:"created_at,omitempty"`
	// StartedAt records earliest confirmed running observation.
	StartedAt *time.Time `json:"started_at,omitempty"`
	// FinishedAt records confirmed task termination time.
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// Rules records rules used for this task.
	Rules *RulesSnapshot `json:"rules,omitempty"`
	// CollectionStatus records current artifact collection status.
	CollectionStatus string `json:"collection_status"`
	// CollectionReason records stable collection diagnostic.
	CollectionReason string `json:"collection_reason"`
	// CollectionAttempts records number of started attempts.
	CollectionAttempts int64 `json:"collection_attempts"`
	// NextAttemptAt records earliest next retry or current attempt lease expiry.
	NextAttemptAt *time.Time `json:"next_attempt_at,omitempty"`
	// CollectionDeadline records end of this task's collection budget.
	CollectionDeadline *time.Time `json:"collection_deadline,omitempty"`
	// Tty records whether the task uses a raw terminal log stream.
	Tty bool `json:"tty"`
}

// RulesSnapshot holds Cron Controller rules snapshot data.
type RulesSnapshot struct {
	// Source records source of the task rules.
	Source string `json:"source"`
	// OutputFields records redacted output field names from the resolved rules.
	OutputFields []string `json:"output_fields"`
}

// ListArtifactsResult holds Cron Controller list artifacts result data.
type ListArtifactsResult struct {
	// Artifacts records matching artifacts in ascending observation order.
	Artifacts []Artifact `json:"artifacts"`
	// OutputFields records output fields known from task snapshots and collected artifacts.
	OutputFields []string `json:"output_fields"`
	// NextCursor records cursor for the next page, if any.
	NextCursor string `json:"next_cursor"`
}

// Artifact holds Cron Controller artifact data.
type Artifact struct {
	// ArtifactID records stable artifact identifier.
	ArtifactID string `json:"artifact_id"`
	// RunID records owning run identifier.
	RunID string `json:"run_id"`
	// TaskID records source Swarm task.
	TaskID string `json:"task_id"`
	// ObservedAt records log observation timestamp.
	ObservedAt *time.Time `json:"observed_at,omitempty"`
	// Stream records originating Docker log stream.
	Stream string `json:"stream"`
	// Fields records only the projected safe fields.
	Fields map[string]ArtifactValue `json:"fields"`
	// SanitizedSource records source reconstructed from the projected fields.
	SanitizedSource string `json:"sanitized_source"`
}

// ArtifactValue holds Cron Controller artifact value data.
type ArtifactValue struct {
	// Type records original scalar type.
	Type string `json:"type"`
	// Value records canonical scalar text.
	Value string `json:"value"`
}

// TaskLogs holds Cron Controller task logs data.
type TaskLogs struct {
	// Availability records availability of logs for the task.
	Availability string `json:"availability"`
	// Reason records stable explanation of unavailable or truncated logs.
	Reason string `json:"reason"`
	// Truncated records whether limits or framing errors omitted output.
	Truncated bool `json:"truncated"`
	// Lines records decoded bounded log lines.
	Lines []LogLine `json:"lines"`
}

// LogLine holds Cron Controller log line data.
type LogLine struct {
	// Timestamp records docker timestamp, if present.
	Timestamp *time.Time `json:"timestamp,omitempty"`
	// Stream records originating Docker log stream.
	Stream string `json:"stream"`
	// Text records safe log text with control characters escaped.
	Text string `json:"text"`
}

// LaunchPreview holds Cron Controller launch preview data.
type LaunchPreview struct {
	// JobID records stable job identifier.
	JobID string `json:"job_id"`
	// RerunOf records optional source run.
	RerunOf string `json:"rerun_of"`
	// ServiceID records previewed service incarnation.
	ServiceID string `json:"service_id"`
	// ServiceVersion records previewed optimistic service version.
	ServiceVersion *uint64 `json:"service_version,omitempty"`
	// Original records allowlisted source run snapshot, when it exists.
	Original *SpecSummary `json:"original,omitempty"`
	// OriginalUnavailableReason records reason an original snapshot is absent.
	OriginalUnavailableReason string `json:"original_unavailable_reason"`
	// Current records allowlisted fresh service snapshot.
	Current *SpecSummary `json:"current,omitempty"`
	// ChangedFields records differences between allowlisted fields.
	ChangedFields map[string]VisibleChange `json:"changed_fields"`
	// ComparisonScope records scope of the comparison.
	ComparisonScope string `json:"comparison_scope"`
	// NextDueAt records next saved schedule occurrence.
	NextDueAt *time.Time `json:"next_due_at,omitempty"`
	// CanStart records whether the current snapshot passed launch checks.
	CanStart bool `json:"can_start"`
	// BlockReason records stable admission block reason.
	BlockReason string `json:"block_reason"`
	// BlockingRunID records slot owner, when it prevented launch.
	BlockingRunID string `json:"blocking_run_id"`
}

// VisibleChange holds Cron Controller visible change data.
type VisibleChange struct {
	// OriginalJSON records original allowlisted value encoded as JSON.
	OriginalJSON string `json:"original_json"`
	// CurrentJSON records current allowlisted value encoded as JSON.
	CurrentJSON string `json:"current_json"`
}

// StartRunRequest holds Cron Controller start run request data.
type StartRunRequest struct {
	// JobID records stable job identifier.
	JobID string `json:"job_id"`
	// RerunOf records optional source run for a rerun.
	RerunOf string `json:"rerun_of"`
	// ServiceID records service incarnation approved in the preview.
	ServiceID string `json:"service_id"`
	// ServiceVersion records optimistic version approved in the preview.
	ServiceVersion *uint64 `json:"service_version,omitempty"`
	// Actor records operator making the launch request.
	Actor string `json:"actor"`
	// Source records source identifies the trusted caller for the operation.
	Source string `json:"source"`
	// IdempotencyKey records required operation identity for idempotent replay.
	IdempotencyKey string `json:"idempotency_key"`
}

// ResolveRunRequest holds Cron Controller resolve run request data.
type ResolveRunRequest struct {
	// RunID records run holding the uncertain slot.
	RunID string `json:"run_id"`
	// ServiceID records service incarnation shown in the resolution preview.
	ServiceID string `json:"service_id"`
	// ServiceVersion records service version shown in the preview when it exists.
	ServiceVersion *uint64 `json:"service_version,omitempty"`
	// ServiceRemoved records whether the targeted service was observed removed.
	ServiceRemoved bool `json:"service_removed"`
	// Actor records operator requesting resolution.
	Actor string `json:"actor"`
	// Reason records required operator justification.
	Reason string `json:"reason"`
	// IdempotencyKey records required operation identity for idempotent replay.
	IdempotencyKey string `json:"idempotency_key"`
}
