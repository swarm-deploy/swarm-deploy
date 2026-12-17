package deploymenttimeline

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
)

const (
	journalPageSize = 100
	maxJournalPages = 20
)

// Builder correlates and normalizes read-only evidence; it owns no execution decisions.
type Builder struct {
	deployments DeploymentReader
	git         GitReader
	events      EventReader
	now         func() time.Time
}

// NewBuilder creates the projection with a clock for a single running-attempt upper bound.
// Events is explicitly optional: nil means Node Journal is disabled.
func NewBuilder(deployments DeploymentReader, git GitReader, events EventReader, now func() time.Time) *Builder {
	return &Builder{deployments: deployments, git: git, events: events, now: now}
}

// Build projects source facts in chronological order. Deployment read failures and cancellation are fatal.
func (b *Builder) Build(ctx context.Context, deploymentID string) (DeploymentTimeline, error) {
	deployment, err := b.deployments.Get(ctx, deploymentID)
	if err != nil {
		return DeploymentTimeline{}, fmt.Errorf("read deployment: %w", err)
	}
	timeline := DeploymentTimeline{
		Deployment: DeploymentSummary{ID: deployment.ID, Stack: deployment.Stack, Commit: deployment.Commit,
			Status: deployment.Status, StartedAt: deployment.StartedAt, FinishedAt: deployment.FinishedAt,
			AttemptCount: deployment.AttemptCount},
		Events: []TimelineEvent{}, Completeness: Completeness{JournalAvailable: b.events != nil},
	}
	commit, commitErr := b.git.Commit(ctx, deployment.Commit)
	if commitErr == nil && !commit.Time.IsZero() {
		timeline.Completeness.CommitResolved = true
		timeline.Events = append(timeline.Events, TimelineEvent{
			ID: "commit:" + deployment.Commit, OccurredAt: commit.Time, Kind: CommitCreated, Severity: Info,
			Actor:  &Actor{Name: safeText(commit.Author), Email: safeText(commit.AuthorEmail)},
			Commit: &CommitRef{Hash: safeText(deployment.Commit), Message: safeText(commit.Message)},
			Title:  "Git commit created",
		})
	}
	now := b.now()
	pages := 0
	attempts := slices.Clone(deployment.Attempts)
	slices.SortFunc(attempts, compareAttempts)
	for i, attempt := range attempts {
		timeline.Events = append(timeline.Events, lifecycle(attempt, deployment.Stack)...)
		b.readAttempt(ctx, deployment.Stack, attempts, i, now, &pages, &timeline)
	}
	if err = ctx.Err(); err != nil {
		return DeploymentTimeline{}, err
	}
	timeline.Events = reduce(timeline.Events, &timeline.Completeness)
	return timeline, nil
}

func compareAttempts(a, b deploymentmodel.Attempt) int {
	if order := a.StartedAt.Compare(b.StartedAt); order != 0 {
		return order
	}
	return strings.Compare(a.ID, b.ID)
}

func (b *Builder) readAttempt(ctx context.Context, stack string, attempts []deploymentmodel.Attempt,
	index int, now time.Time, pages *int, timeline *DeploymentTimeline,
) {
	attempt := attempts[index]
	targets := targetNames(stack, attempt)
	if attempt.StartedAt.IsZero() || len(targets) == 0 {
		timeline.Completeness.CorrelationIncomplete = true
		return
	}
	to := now
	if attempt.FinishedAt != nil {
		to = *attempt.FinishedAt
	}
	if to.Before(attempt.StartedAt) {
		timeline.Completeness.CorrelationIncomplete = true
		return
	}
	if b.events == nil {
		return
	}
	query := clusterdomain.JournalQuery{From: attempt.StartedAt, To: &to, Ascending: true,
		StackNames: []string{stack}, ServiceNames: targets, Limit: journalPageSize}
	seenCursors := map[string]bool{}
	for {
		if *pages >= maxJournalPages {
			timeline.Completeness.JournalTruncated = true
			return
		}
		*pages++
		page, err := b.events.SearchEvents(ctx, query)
		if err != nil {
			timeline.Completeness.JournalAvailable = false
			return
		}
		correlatePage(page, query, attempts, index, now, timeline)
		if page.NextCursor == "" {
			return
		}
		if seenCursors[page.NextCursor] {
			timeline.Completeness.JournalTruncated = true
			return
		}
		seenCursors[page.NextCursor] = true
		query.Cursor = page.NextCursor
	}
}

func correlatePage(page clusterdomain.JournalEventPage, query clusterdomain.JournalQuery,
	attempts []deploymentmodel.Attempt, index int, now time.Time, timeline *DeploymentTimeline,
) {
	for _, source := range page.Events {
		if !correlates(source, query.StackNames[0], query.ServiceNames, query.From, *query.To) {
			continue
		}
		if ambiguous(source, attempts, index, now) {
			timeline.Completeness.CorrelationIncomplete = true
			continue
		}
		if event, ok := normalize(source, attempts[index]); ok {
			timeline.Events = append(timeline.Events, event)
		}
	}
}

func targetNames(stack string, attempt deploymentmodel.Attempt) []string {
	targets := []string{}
	for _, service := range attempt.TargetServices {
		if service == "" || slices.Contains(attempt.SkippedServices, service) {
			continue
		}
		targets = append(targets, stack+"_"+service)
	}
	slices.Sort(targets)
	return slices.Compact(targets)
}

func correlates(event clusterdomain.JournalEvent, stack string, targets []string, from, to time.Time) bool {
	return event.StackName == stack && slices.Contains(targets, event.ServiceName) &&
		!event.OccurredAt.Before(from) && !event.OccurredAt.After(to)
}

// An overlapping execution cannot own a journal event uniquely. Omit rather than misattribute it.
func ambiguous(event clusterdomain.JournalEvent, attempts []deploymentmodel.Attempt, current int, now time.Time) bool {
	for i, attempt := range attempts {
		if i == current {
			continue
		}
		to := now
		if attempt.FinishedAt != nil {
			to = *attempt.FinishedAt
		}
		if correlates(event, event.StackName, targetNames(event.StackName, attempt), attempt.StartedAt, to) {
			return true
		}
	}
	return false
}

func lifecycle(attempt deploymentmodel.Attempt, stack string) []TimelineEvent {
	ref := &AttemptRef{ID: safeText(attempt.ID), Number: attempt.Number}
	events := []TimelineEvent{}
	if !attempt.StartedAt.IsZero() {
		events = append(events, TimelineEvent{ID: "attempt:" + attempt.ID + ":start", OccurredAt: attempt.StartedAt,
			Kind: AttemptStarted, Severity: Info, Attempt: ref, Title: "Deployment attempt started",
			Selection: &ServiceSelection{Targets: safeTexts(attempt.TargetServices),
				Skipped: safeTexts(attempt.SkippedServices)}})
	}
	for _, job := range attempt.InitJobs {
		events = append(events, initJobEvents(job, stack, ref)...)
	}
	events = append(events, stageEvents(attempt, ref)...)
	if attempt.FinishedAt == nil {
		return events
	}
	kind, severity := attemptOutcome(attempt.Status)
	if kind == "" {
		return events
	}
	event := TimelineEvent{ID: "attempt:" + attempt.ID + ":finish", OccurredAt: *attempt.FinishedAt,
		Kind: kind, Severity: severity, Attempt: ref, Title: "Deployment attempt " + string(attempt.Status)}
	if severity == Error {
		event.Diagnostic = &Diagnostic{Code: safeText(attempt.ErrorCode), Summary: event.Title,
			Detail: safeText(attempt.ErrorDiagnostic)}
	}
	return append(events, event)
}

func stageEvents(attempt deploymentmodel.Attempt, ref *AttemptRef) []TimelineEvent {
	events := []TimelineEvent{}
	for index, stage := range attempt.Stages {
		stageRef := &StageRef{Phase: stage.Phase, Status: stage.Status}
		id := fmt.Sprintf("attempt:%s:stage:%s:", ref.ID, stage.Phase)
		if index > 0 && !stage.StartedAt.IsZero() {
			events = append(events, TimelineEvent{
				ID: id + "start", OccurredAt: stage.StartedAt, Kind: StageStarted, Severity: Info,
				Attempt: ref, Stage: stageRef, Title: "Deployment stage started",
			})
		}
		if stage.FinishedAt == nil || stage.FinishedAt.IsZero() {
			continue
		}
		events = append(events, TimelineEvent{
			ID: id + "finish", OccurredAt: *stage.FinishedAt, Kind: StageFinished,
			Severity: stageSeverity(stage.Status), Attempt: ref, Stage: stageRef,
			Title: "Deployment stage " + string(stage.Status),
		})
	}
	return events
}

func stageSeverity(status deploymentmodel.StageStatus) Severity {
	switch status {
	case deploymentmodel.StageFailed:
		return Error
	case deploymentmodel.StageUnknown:
		return Warning
	case deploymentmodel.StagePending, deploymentmodel.StageRunning, deploymentmodel.StageSucceeded,
		deploymentmodel.StageSkipped:
		return Info
	default:
		return Info
	}
}

func attemptOutcome(status deploymentmodel.Status) (EventKind, Severity) {
	switch status {
	case deploymentmodel.Succeeded:
		return AttemptSucceeded, Info
	case deploymentmodel.Failed:
		return AttemptFailed, Error
	case deploymentmodel.Interrupted:
		return AttemptInterrupted, Error
	case deploymentmodel.Running, deploymentmodel.Superseded:
		return "", Info
	}
	return "", Info
}

func initJobEvents(job deploymentmodel.InitJobExecution, stack string, ref *AttemptRef) []TimelineEvent {
	base := TimelineEvent{Attempt: ref, Service: &ServiceRef{Name: safeText(stack + "_" + job.ServiceName)},
		InitJob: &InitJobRef{Name: safeText(job.JobName), Ordinal: job.Ordinal}, Severity: Info}
	id := fmt.Sprintf("attempt:%s:job:%d:", ref.ID, job.Ordinal)
	events := []TimelineEvent{}
	if !job.StartedAt.IsZero() {
		start := base
		start.ID, start.OccurredAt, start.Kind, start.Title = id+"start", job.StartedAt, InitJobStarted, "Init Job started"
		events = append(events, start)
	}
	if job.FinishedAt.IsZero() {
		return events
	}
	finish := base
	finish.ID, finish.OccurredAt = id+"finish", job.FinishedAt
	switch job.Status {
	case deploymentmodel.InitJobSucceeded:
		finish.Kind, finish.Title = InitJobSucceeded, "Init Job succeeded"
	case deploymentmodel.InitJobFailed:
		finish.Kind, finish.Severity, finish.Title = InitJobFailed, Error, "Init Job failed"
	case deploymentmodel.InitJobInterrupted:
		finish.Kind, finish.Severity, finish.Title = InitJobInterrupted, Error, "Init Job interrupted"
	default:
		return events
	}
	if finish.Severity == Error {
		finish.Diagnostic = &Diagnostic{Code: "init_job_" + string(job.Status), Summary: finish.Title}
	}
	return append(events, finish)
}
