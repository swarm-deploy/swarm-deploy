package handlers

import (
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
)

func cronRunSummary(source domain.ServiceRun) generated.CronRunSummary {
	return generated.CronRunSummary{
		RunID:               source.Run.RunID,
		TriggerSource:       source.Run.TriggerSource,
		Actor:               source.Run.Actor,
		Status:              source.Run.Status,
		Reason:              source.Run.Reason,
		ScheduledAt:         cronOptional(source.Run.ScheduledAt, generated.NewOptDateTime),
		CreatedAt:           cronOptional(source.Run.CreatedAt, generated.NewOptDateTime),
		StartedAt:           cronOptional(source.Run.StartedAt, generated.NewOptDateTime),
		FinishedAt:          cronOptional(source.Run.FinishedAt, generated.NewOptDateTime),
		Artifacts:           cronSlice(source.Artifacts, cronArtifact),
		ArtifactsNextCursor: source.ArtifactsNextCursor,
	}
}

func cronListRunsResult(source domain.ServiceRunsResult) generated.CronListRunsResult {
	return generated.CronListRunsResult{
		Runs:            cronSlice(source.Runs, cronRunSummary),
		NextCursor:      source.NextCursor,
		ScheduleGaps:    cronSlice(source.ScheduleGaps, cronScheduleGap),
		LastReconcileAt: cronOptional(source.LastReconcileAt, generated.NewOptDateTime),
	}
}

func cronScheduleGap(source domain.ScheduleGap) generated.CronScheduleGap {
	return generated.CronScheduleGap{
		From:   cronOptional(source.From, generated.NewOptDateTime),
		To:     cronOptional(source.To, generated.NewOptDateTime),
		Count:  cronOptional(source.Count, generated.NewOptInt64),
		Reason: source.Reason,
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
		ArtifactID: source.ArtifactID,
		ObservedAt: cronOptional(source.ObservedAt, generated.NewOptDateTime),
		Fields: cronMap(source.Fields, func(field domain.ArtifactValue) string {
			return field.Value
		}),
	}
}

func cronOptional[T, W any](source *T, wrap func(T) W) W {
	if source == nil {
		var zero W
		return zero
	}
	return wrap(*source)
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
