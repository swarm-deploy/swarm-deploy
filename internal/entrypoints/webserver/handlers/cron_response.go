package handlers

import (
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
)

func cronListJobsResult(source domain.ListJobsResult) generated.CronListJobsResult {
	return generated.CronListJobsResult{
		Jobs:            cronSlice(source.Jobs, cronJob),
		LastReconcileAt: cronOptional(source.LastReconcileAt, generated.NewOptDateTime),
	}
}

func cronJob(source domain.Job) generated.CronJob {
	return generated.CronJob{
		JobID:            source.JobID,
		ServiceName:      source.ServiceName,
		StackName:        source.StackName,
		CurrentServiceID: source.CurrentServiceID,
		ServiceExists:    source.ServiceExists,
		Active:           source.Active,
		ScheduleExpr:     source.ScheduleExpr,
		EffectiveTz:      source.EffectiveTZ,
		NextDueAt:        cronOptional(source.NextDueAt, generated.NewOptDateTime),
		NextDueTimes:     cronArray(source.NextDueTimes),
		SpecError:        source.SpecError,
		MappingError:     source.MappingError,
		Blocked:          source.Blocked,
		BlockReason:      source.BlockReason,
		BlockingRunID:    source.BlockingRunID,
		LastRun:          cronOptionalModel(source.LastRun, cronRun, generated.NewOptCronRun),
		LastSuccessRun:   cronOptionalModel(source.LastSuccessRun, cronRun, generated.NewOptCronRun),
		ObservedVersion:  cronOptional(source.ObservedVersion, generated.NewOptUint64),
		LastReconcileAt:  cronOptional(source.LastReconcileAt, generated.NewOptDateTime),
	}
}

func cronRun(source domain.Run) generated.CronRun {
	return generated.CronRun{
		RunID:            source.RunID,
		JobID:            source.JobID,
		ServiceID:        source.ServiceID,
		SpecSummary:      cronOptionalModel(source.SpecSummary, cronSpecSummary, generated.NewOptCronSpecSummary),
		ScheduleExpr:     source.ScheduleExpr,
		EffectiveTz:      source.EffectiveTZ,
		TriggerSource:    source.TriggerSource,
		Actor:            source.Actor,
		RerunOf:          source.RerunOf,
		Stage:            source.Stage,
		Status:           source.Status,
		Reason:           source.Reason,
		HoldsSlot:        source.HoldsSlot,
		BlockingRunID:    source.BlockingRunID,
		CollectionStatus: source.CollectionStatus,
		CollectionReason: source.CollectionReason,
		ScheduledAt:      cronOptional(source.ScheduledAt, generated.NewOptDateTime),
		StartedAt:        cronOptional(source.StartedAt, generated.NewOptDateTime),
		FinishedAt:       cronOptional(source.FinishedAt, generated.NewOptDateTime),
		CreatedAt:        cronOptional(source.CreatedAt, generated.NewOptDateTime),
		UpdatedAt:        cronOptional(source.UpdatedAt, generated.NewOptDateTime),
	}
}

func cronSpecSummary(source domain.SpecSummary) generated.CronSpecSummary {
	return generated.CronSpecSummary{
		ServiceID:              source.ServiceID,
		ServiceVersion:         source.ServiceVersion,
		Image:                  source.Image,
		ImageDigest:            source.ImageDigest,
		Mode:                   source.Mode,
		Replicas:               cronOptional(source.Replicas, generated.NewOptUint64),
		RestartPolicyCondition: source.RestartPolicyCondition,
		UpdateFailureAction:    source.UpdateFailureAction,
		Schedule:               source.Schedule,
		EffectiveTz:            source.EffectiveTZ,
		RulesSource:            source.RulesSource,
		OutputFields:           cronArray(source.OutputFields),
		EnvCount:               source.EnvCount,
		ArgsCount:              source.ArgsCount,
		MountsCount:            source.MountsCount,
		SecretsCount:           source.SecretsCount,
		ConfigsCount:           source.ConfigsCount,
	}
}

func cronListRunsResult(source domain.ListRunsResult) generated.CronListRunsResult {
	return generated.CronListRunsResult{
		Runs:            cronSlice(source.Runs, cronRun),
		NextCursor:      source.NextCursor,
		ScheduleGaps:    cronSlice(source.ScheduleGaps, cronScheduleGap),
		Coverage:        cronOptionalModel(source.Coverage, cronCoverage, generated.NewOptCronCoverage),
		LastReconcileAt: cronOptional(source.LastReconcileAt, generated.NewOptDateTime),
	}
}

func cronScheduleGap(source domain.ScheduleGap) generated.CronScheduleGap {
	return generated.CronScheduleGap{
		JobID:  source.JobID,
		From:   cronOptional(source.From, generated.NewOptDateTime),
		To:     cronOptional(source.To, generated.NewOptDateTime),
		Count:  cronOptional(source.Count, generated.NewOptInt64),
		Reason: source.Reason,
	}
}

func cronCoverage(source domain.Coverage) generated.CronCoverage {
	return generated.CronCoverage{
		IncompleteObservations: source.IncompleteObservations,
		UnmappedJobs:           source.UnmappedJobs,
		PendingCollections:     source.PendingCollections,
		LastIncompleteAt:       cronOptional(source.LastIncompleteAt, generated.NewOptDateTime),
	}
}

func cronRunDetails(source domain.RunDetails) generated.CronRunDetails {
	return generated.CronRunDetails{
		Run:                   cronOptionalModel(source.Run, cronRun, generated.NewOptCronRun),
		Tasks:                 cronSlice(source.Tasks, cronRunTask),
		Reruns:                cronSlice(source.Reruns, cronRun),
		OriginalRun:           cronOptionalModel(source.OriginalRun, cronRun, generated.NewOptCronRun),
		Artifacts:             cronSlice(source.Artifacts, cronArtifact),
		ArtifactsNextCursor:   source.ArtifactsNextCursor,
		CanResolve:            source.CanResolve,
		ResolveBlockReason:    source.ResolveBlockReason,
		CurrentServiceID:      source.CurrentServiceID,
		CurrentServiceVersion: cronOptional(source.CurrentServiceVersion, generated.NewOptUint64),
		ServiceRemoved:        source.ServiceRemoved,
		SlotHeld:              source.SlotHeld,
		LastReconcileAt:       cronOptional(source.LastReconcileAt, generated.NewOptDateTime),
	}
}

func cronRunTask(source domain.RunTask) generated.CronRunTask {
	return generated.CronRunTask{
		TaskID:             source.TaskID,
		RunID:              source.RunID,
		Slot:               source.Slot,
		DesiredState:       source.DesiredState,
		State:              source.State,
		NodeID:             source.NodeID,
		NodeOs:             source.NodeOS,
		NodeArch:           source.NodeArch,
		Image:              source.Image,
		ImageDigest:        source.ImageDigest,
		ExitCode:           cronOptional(source.ExitCode, generated.NewOptInt64),
		ErrorMessage:       source.ErrorMessage,
		CreatedAt:          cronOptional(source.CreatedAt, generated.NewOptDateTime),
		StartedAt:          cronOptional(source.StartedAt, generated.NewOptDateTime),
		FinishedAt:         cronOptional(source.FinishedAt, generated.NewOptDateTime),
		Rules:              cronOptionalModel(source.Rules, cronRulesSnapshot, generated.NewOptCronRulesSnapshot),
		CollectionStatus:   source.CollectionStatus,
		CollectionReason:   source.CollectionReason,
		CollectionAttempts: source.CollectionAttempts,
		NextAttemptAt:      cronOptional(source.NextAttemptAt, generated.NewOptDateTime),
		CollectionDeadline: cronOptional(source.CollectionDeadline, generated.NewOptDateTime),
		Tty:                source.Tty,
	}
}

func cronRulesSnapshot(source domain.RulesSnapshot) generated.CronRulesSnapshot {
	return generated.CronRulesSnapshot{
		Source:       source.Source,
		OutputFields: cronArray(source.OutputFields),
	}
}

func cronListArtifactsResult(source domain.ListArtifactsResult) generated.CronListArtifactsResult {
	return generated.CronListArtifactsResult{
		Artifacts:    cronSlice(source.Artifacts, cronArtifact),
		OutputFields: cronArray(source.OutputFields),
		NextCursor:   source.NextCursor,
	}
}

func cronArtifact(source domain.Artifact) generated.CronArtifact {
	return generated.CronArtifact{
		ArtifactID:      source.ArtifactID,
		RunID:           source.RunID,
		TaskID:          source.TaskID,
		ObservedAt:      cronOptional(source.ObservedAt, generated.NewOptDateTime),
		Stream:          source.Stream,
		Fields:          cronMap(source.Fields, cronArtifactValue),
		SanitizedSource: source.SanitizedSource,
	}
}

func cronArtifactValue(source domain.ArtifactValue) generated.CronArtifactValue {
	return generated.CronArtifactValue{
		Type:  source.Type,
		Value: source.Value,
	}
}

func cronTaskLogs(source domain.TaskLogs) generated.CronTaskLogs {
	return generated.CronTaskLogs{
		Availability: source.Availability,
		Reason:       source.Reason,
		Truncated:    source.Truncated,
		Lines:        cronSlice(source.Lines, cronLogLine),
	}
}

func cronLogLine(source domain.LogLine) generated.CronLogLine {
	return generated.CronLogLine{
		Timestamp: cronOptional(source.Timestamp, generated.NewOptDateTime),
		Stream:    source.Stream,
		Text:      source.Text,
	}
}

func cronLaunchPreview(source domain.LaunchPreview) generated.CronLaunchPreview {
	return generated.CronLaunchPreview{
		JobID:                     source.JobID,
		RerunOf:                   source.RerunOf,
		ServiceID:                 source.ServiceID,
		ServiceVersion:            cronOptional(source.ServiceVersion, generated.NewOptUint64),
		Original:                  cronOptionalModel(source.Original, cronSpecSummary, generated.NewOptCronSpecSummary),
		OriginalUnavailableReason: source.OriginalUnavailableReason,
		Current:                   cronOptionalModel(source.Current, cronSpecSummary, generated.NewOptCronSpecSummary),
		ChangedFields:             cronMap(source.ChangedFields, cronVisibleChange),
		ComparisonScope:           source.ComparisonScope,
		NextDueAt:                 cronOptional(source.NextDueAt, generated.NewOptDateTime),
		CanStart:                  source.CanStart,
		BlockReason:               source.BlockReason,
		BlockingRunID:             source.BlockingRunID,
	}
}

func cronVisibleChange(source domain.VisibleChange) generated.CronVisibleChange {
	return generated.CronVisibleChange{
		OriginalJSON: source.OriginalJSON,
		CurrentJSON:  source.CurrentJSON,
	}
}

func cronOptional[T, W any](source *T, wrap func(T) W) W {
	if source == nil {
		var zero W
		return zero
	}
	return wrap(*source)
}

func cronOptionalModel[T, W, O any](source *T, convert func(T) W, wrap func(W) O) O {
	if source == nil {
		var zero O
		return zero
	}
	return wrap(convert(*source))
}

func cronSlice[T, W any](source []T, convert func(T) W) []W {
	result := make([]W, len(source))
	for i, value := range source {
		result[i] = convert(value)
	}
	return result
}

func cronArray[T any](source []T) []T {
	if source == nil {
		return []T{}
	}
	return source
}

func cronMap[T, W any](source map[string]T, convert func(T) W) map[string]W {
	result := make(map[string]W, len(source))
	for key, value := range source {
		result[key] = convert(value)
	}
	return result
}
