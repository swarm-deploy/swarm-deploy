package operations

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	crondomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
)

const maxCronJobSelectionOptions = 12

func (t *Turn) collectCronJobStart(
	ctx context.Context, op PendingOperation, target string,
) (string, domain.TokenUsage) {
	if !t.OperationAllowed(op.Type) {
		t.pending.delete(t.conversationID)
		return t.texts.Text("operation.forbidden"), domain.TokenUsage{}
	}
	if t.cronJobs == nil {
		t.pending.delete(t.conversationID)
		return t.texts.Text("operation.cron_unavailable"), domain.TokenUsage{}
	}
	jobsResult, err := t.cronJobs.ListJobs(ctx)
	if err != nil {
		t.pending.delete(t.conversationID)
		return t.texts.Text("operation.cron_unavailable"), domain.TokenUsage{}
	}

	existing := existingCronJobs(jobsResult.Jobs)
	target = strings.TrimSpace(target)
	if target == "" {
		if len(existing) == 0 {
			t.pending.delete(t.conversationID)
			return t.texts.Text("operation.cron_no_jobs"), domain.TokenUsage{}
		}
		t.next = &op
		if len(existing) <= maxCronJobSelectionOptions {
			t.selection = cronJobSelection(existing)
		}
		return t.texts.Text("operation.ask_cron_job"), domain.TokenUsage{}
	}

	var usage domain.TokenUsage
	matches := matchCronJobTargets(jobsResult.Jobs, target)
	if len(matches) == 0 && len(existing) > 0 {
		matches, usage = t.resolveCronJobWithLLM(ctx, existing, target)
	}
	switch len(matches) {
	case 0:
		t.next = &op
		if len(existing) > 0 && len(existing) <= maxCronJobSelectionOptions {
			t.selection = cronJobSelection(existing)
		}
		return t.texts.Format("operation.cron_job_not_found", map[string]any{"Target": target}), usage
	case 1:
		return t.prepareCronJobStart(op, matches[0]), usage
	default:
		t.next = &op
		t.selection = cronJobSelection(matches)
		return t.texts.Text("operation.ambiguous_cron_job"), usage
	}
}

func (t *Turn) prepareCronJobStart(op PendingOperation, job crondomain.Job) string {
	display := cronDisplayTarget(job)
	if !job.ServiceExists || strings.TrimSpace(job.CurrentServiceID) == "" {
		t.pending.delete(t.conversationID)
		return t.texts.Format("operation.cron_service_missing", map[string]any{"Job": display})
	}
	if reason := strings.TrimSpace(job.SpecError); reason != "" {
		t.pending.delete(t.conversationID)
		return t.texts.Format("operation.cron_spec_invalid", map[string]any{"Job": display, "Reason": reason})
	}
	if job.Blocked {
		t.pending.delete(t.conversationID)
		t.navigation = cronHistoryNavigation(job.StackName, cronComposeService(job), job.BlockingRunID)
		return t.formatCronBlocked(display, job.BlockReason)
	}

	op.Stack = job.StackName
	op.Service = cronComposeService(job)
	op.CronStartPlan = CronStartPlan{
		Request: tools.CronJobStartRequest{
			JobID:          job.JobID,
			Stack:          job.StackName,
			Service:        cronComposeService(job),
			ServiceName:    job.ServiceName,
			ServiceID:      job.CurrentServiceID,
			IdempotencyKey: uuid.NewString(),
		},
		ScheduleExpr: strings.TrimSpace(job.ScheduleExpr),
		EffectiveTZ:  strings.TrimSpace(job.EffectiveTZ),
	}
	return t.confirmOperation(op)
}

func (f *Flow) confirmCronJobStart(plan CronStartPlan) string {
	job := cronPlanDisplayTarget(plan.Request)
	if plan.ScheduleExpr != "" {
		timezone := plan.EffectiveTZ
		if timezone == "" {
			timezone = "UTC"
		}
		return f.texts.Format("operation.confirm_cron_job_start", map[string]any{
			"Job":      job,
			"Schedule": plan.ScheduleExpr,
			"Timezone": timezone,
		})
	}
	return f.texts.Format("operation.confirm_cron_job_start_no_schedule", map[string]any{"Job": job})
}

func (t *Turn) formatCronStartError(plan CronStartPlan, err error) string {
	if errors.Is(err, crondomain.ErrNotFound) {
		return t.texts.Text("operation.service_changed")
	}
	if errors.Is(err, crondomain.ErrUnavailable) {
		return t.texts.Text("operation.cron_unavailable")
	}

	var detail *crondomain.OperationError
	var reason, blockingRunID string
	if errors.As(err, &detail) {
		reason = strings.ToLower(strings.TrimSpace(detail.Reason))
		if reason == "" {
			reason = strings.TrimSpace(detail.Message)
		}
		blockingRunID = strings.TrimSpace(detail.BlockingRunID)
	}

	job := cronPlanDisplayTarget(plan.Request)
	switch {
	case errors.Is(err, crondomain.ErrConflict):
		t.navigation = cronHistoryNavigation(plan.Request.Stack, plan.Request.Service, blockingRunID)
		return t.formatCronBlocked(job, reason)
	case errors.Is(err, crondomain.ErrUnprocessable):
		if reason != "" {
			return t.texts.Format("operation.cron_spec_invalid", map[string]any{"Job": job, "Reason": reason})
		}
	}
	return t.texts.Format("operation.failed", map[string]any{"Error": strings.TrimSpace(err.Error())})
}

func cronHistoryNavigation(stack, service, runID string) []domain.Navigation {
	return []domain.Navigation{{
		Type: domain.NavigationCronHistory, Stack: stack, Service: service, RunID: strings.TrimSpace(runID),
	}}
}

func (t *Turn) formatCronBlocked(job, reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "blocked"
	}
	return t.texts.Format("operation.cron_blocked", map[string]any{"Job": job, "Reason": reason})
}

func existingCronJobs(jobs []crondomain.Job) []crondomain.Job {
	existing := make([]crondomain.Job, 0, len(jobs))
	for _, job := range jobs {
		if job.ServiceExists {
			existing = append(existing, job)
		}
	}
	return existing
}

func matchCronJobTargets(jobs []crondomain.Job, target string) []crondomain.Job {
	if matches := filterCronJobs(jobs, func(job crondomain.Job) bool {
		return job.JobID != "" && job.JobID == target
	}); len(matches) > 0 {
		return preferExistingCronJobs(matches)
	}

	normalized := strings.Trim(target, "/")
	if stack, service, ok := strings.Cut(normalized, "/"); ok && stack != "" && service != "" {
		if matches := matchCronJobByQualified(jobs, stack, service); len(matches) > 0 {
			return matches
		}
	}

	for _, matchFn := range []func(crondomain.Job) bool{
		func(job crondomain.Job) bool { return job.ServiceName == target },
		func(job crondomain.Job) bool { return cronComposeService(job) == target },
		func(job crondomain.Job) bool { return job.StackName != "" && job.StackName == target },
		func(job crondomain.Job) bool {
			return strings.EqualFold(job.ServiceName, target) || strings.EqualFold(cronComposeService(job), target)
		},
		func(job crondomain.Job) bool {
			return job.StackName != "" && strings.EqualFold(job.StackName, target)
		},
	} {
		if matches := filterCronJobs(jobs, matchFn); len(matches) > 0 {
			return preferExistingCronJobs(matches)
		}
	}

	if normTarget := normalizeCronTargetKey(target); normTarget != "" {
		if matches := filterCronJobs(jobs, func(job crondomain.Job) bool {
			return normalizeCronTargetKey(cronDisplayTarget(job)) == normTarget ||
				normalizeCronTargetKey(job.ServiceName) == normTarget ||
				normalizeCronTargetKey(cronComposeService(job)) == normTarget ||
				(job.StackName != "" && normalizeCronTargetKey(job.StackName) == normTarget)
		}); len(matches) > 0 {
			return preferExistingCronJobs(matches)
		}
	}

	lowerTarget := strings.ToLower(target)
	if matches := filterCronJobs(jobs, func(job crondomain.Job) bool {
		return strings.Contains(strings.ToLower(cronDisplayTarget(job)), lowerTarget) ||
			strings.Contains(strings.ToLower(job.ServiceName), lowerTarget)
	}); len(matches) > 0 {
		return preferExistingCronJobs(matches)
	}
	return nil
}

func matchCronJobByQualified(jobs []crondomain.Job, stack, service string) []crondomain.Job {
	if matches := filterCronJobs(jobs, func(job crondomain.Job) bool {
		return job.JobID != "" && job.JobID == service
	}); len(matches) > 0 {
		return preferExistingCronJobs(matches)
	}

	normService := normalizeCronTargetKey(service)
	lowerService := strings.ToLower(service)
	for _, matchFn := range []func(crondomain.Job) bool{
		func(job crondomain.Job) bool {
			return job.StackName == stack && (cronComposeService(job) == service || job.ServiceName == service)
		},
		func(job crondomain.Job) bool {
			return strings.EqualFold(job.StackName, stack) &&
				(strings.EqualFold(cronComposeService(job), service) || strings.EqualFold(job.ServiceName, service))
		},
		func(job crondomain.Job) bool {
			return normService != "" && strings.EqualFold(job.StackName, stack) &&
				(normalizeCronTargetKey(cronComposeService(job)) == normService ||
					normalizeCronTargetKey(job.ServiceName) == normService)
		},
		func(job crondomain.Job) bool {
			return strings.EqualFold(job.StackName, stack) &&
				(strings.Contains(strings.ToLower(cronComposeService(job)), lowerService) ||
					strings.Contains(strings.ToLower(job.ServiceName), lowerService))
		},
	} {
		if matches := filterCronJobs(jobs, matchFn); len(matches) > 0 {
			return preferExistingCronJobs(matches)
		}
	}
	return nil
}

func normalizeCronTargetKey(value string) string {
	var b strings.Builder
	b.Grow(len(value))
	prevSep := true
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if r == '/' || r == '_' || r == '-' || r == ' ' || r == '\t' {
			if !prevSep {
				b.WriteByte('-')
				prevSep = true
			}
			continue
		}
		b.WriteRune(r)
		prevSep = false
	}
	return strings.TrimSuffix(b.String(), "-")
}

func (t *Turn) resolveCronJobWithLLM(
	ctx context.Context, jobs []crondomain.Job, target string,
) ([]crondomain.Job, domain.TokenUsage) {
	if t.serviceTargets == nil || t.serviceTargets.chat == nil || len(jobs) == 0 {
		return nil, domain.TokenUsage{}
	}
	maxTokens := targetResolverMaxTokens
	if t.serviceTargets.reasoningEffort != "" {
		maxTokens = targetResolverReasoningMaxTokens
	}
	candidates, byKey := cronJobCandidates(jobs)
	completion, err := t.serviceTargets.chat.Complete(ctx, domain.CompletionRequest{
		Model:           t.serviceTargets.modelName,
		Temperature:     0,
		MaxTokens:       maxTokens,
		ReasoningEffort: t.serviceTargets.reasoningEffort,
		Messages: []domain.ModelMessage{
			{Role: "system", Content: targetResolverSystemPrompt},
			{
				Role:    "user",
				Content: "Target: " + target + "\nCandidates:\n" + strings.Join(candidates, "\n"),
			},
		},
	})
	if err != nil {
		slog.WarnContext(ctx, "[assistant] cron job target resolver fallback failed", slog.Any("err", err))
		return nil, completion.Usage
	}
	if completion.FinishReason == "length" && strings.TrimSpace(completion.Content) == "" {
		slog.WarnContext(ctx, "[assistant] cron job target resolver truncated before JSON output")
		return nil, completion.Usage
	}
	return validateCronTargetDecision(byKey, completion.Content), completion.Usage
}

func cronJobCandidates(jobs []crondomain.Job) ([]string, map[string]crondomain.Job) {
	displayCounts := make(map[string]int, len(jobs))
	for _, job := range jobs {
		displayCounts[cronDisplayTarget(job)]++
	}
	candidates := make([]string, 0, len(jobs))
	byKey := make(map[string]crondomain.Job, len(jobs))
	for _, job := range jobs {
		key := cronDisplayTarget(job)
		if displayCounts[key] > 1 || key == "" {
			key = job.JobID
		}
		if key == "" {
			continue
		}
		candidates = append(candidates, key)
		byKey[strings.ToLower(key)] = job
	}
	return candidates, byKey
}

func validateCronTargetDecision(byKey map[string]crondomain.Job, content string) []crondomain.Job {
	var decision targetResolverDecision
	if err := json.Unmarshal([]byte(strings.TrimSpace(content)), &decision); err != nil {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(decision.Status)) {
	case "exact":
		if job, ok := byKey[strings.ToLower(strings.TrimSpace(decision.Candidate))]; ok {
			return []crondomain.Job{job}
		}
	case targetStatusAmbiguous:
		matches := make([]crondomain.Job, 0, len(decision.Candidates))
		seen := make(map[string]struct{}, len(decision.Candidates))
		for _, candidate := range decision.Candidates {
			key := strings.ToLower(strings.TrimSpace(candidate))
			if _, dup := seen[key]; dup {
				continue
			}
			if job, ok := byKey[key]; ok {
				seen[key] = struct{}{}
				matches = append(matches, job)
			}
		}
		if len(matches) > 1 {
			return matches
		}
	}
	return nil
}

func filterCronJobs(jobs []crondomain.Job, match func(crondomain.Job) bool) []crondomain.Job {
	var matched []crondomain.Job
	for _, job := range jobs {
		if match(job) {
			matched = append(matched, job)
		}
	}
	return matched
}

func preferExistingCronJobs(matches []crondomain.Job) []crondomain.Job {
	if len(matches) <= 1 {
		return matches
	}
	existing := existingCronJobs(matches)
	if len(existing) > 0 {
		return existing
	}
	return matches
}

func cronJobSelection(jobs []crondomain.Job) *domain.Selection {
	displayCounts := make(map[string]int, len(jobs))
	for _, job := range jobs {
		displayCounts[cronDisplayTarget(job)]++
	}
	options := make([]domain.SelectionOption, 0, len(jobs))
	for _, job := range jobs {
		display := cronDisplayTarget(job)
		value := display
		if displayCounts[display] > 1 || value == "" {
			value = job.JobID
		}
		options = append(options, domain.SelectionOption{
			Label:       cronComposeService(job),
			Description: cronSelectionDescription(job),
			Value:       value,
		})
	}
	return &domain.Selection{Options: options}
}

func cronSelectionDescription(job crondomain.Job) string {
	var parts []string
	if job.StackName != "" {
		parts = append(parts, job.StackName)
	}
	if schedule := strings.TrimSpace(job.ScheduleExpr); schedule != "" {
		if tz := strings.TrimSpace(job.EffectiveTZ); tz != "" {
			parts = append(parts, fmt.Sprintf("%s (%s)", schedule, tz))
		} else {
			parts = append(parts, schedule)
		}
	}
	return strings.Join(parts, " · ")
}

func cronComposeService(job crondomain.Job) string {
	if job.StackName != "" {
		return strings.TrimPrefix(job.ServiceName, job.StackName+"_")
	}
	return job.ServiceName
}

func cronDisplayTarget(job crondomain.Job) string {
	if job.StackName != "" {
		return job.StackName + "/" + cronComposeService(job)
	}
	return job.ServiceName
}

func cronPlanDisplayTarget(req tools.CronJobStartRequest) string {
	if req.Stack != "" {
		return req.Stack + "/" + req.Service
	}
	return req.Service
}
