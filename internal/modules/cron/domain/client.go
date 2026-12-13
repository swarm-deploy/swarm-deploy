package domain

import "context"

//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=client.go -destination=cronmock/mock_client.go -package=cronmock

// Reader provides read-only Cron history and projected artifacts.
type Reader interface {
	// ListJobs returns discovered jobs and their latest run summaries.
	ListJobs(ctx context.Context) (ListJobsResult, error)
	// ListRuns returns a page of matching runs and schedule coverage.
	ListRuns(ctx context.Context, query ListRunsQuery) (ListRunsResult, error)
	// GetRun returns a run, its tasks, rerun links, and first artifact page.
	GetRun(ctx context.Context, runID string) (RunDetails, error)
	// ListRunArtifacts returns a filtered page of a run's projected artifacts.
	ListRunArtifacts(ctx context.Context, runID string, query ArtifactsQuery) (ListArtifactsResult, error)
}

// Client adds logs and operator actions to the read-only Cron port.
type Client interface {
	Reader
	// GetTaskLogs returns a bounded tail of logs for a task attributed to the run.
	GetTaskLogs(ctx context.Context, runID, taskID string, tail int32) (TaskLogs, error)
	// GetLaunchPreview returns an allowlisted comparison and admission decision.
	GetLaunchPreview(ctx context.Context, jobID, rerunOf string) (LaunchPreview, error)
	// StartRun submits an idempotent launch using the previewed service revision.
	StartRun(ctx context.Context, request StartRunRequest) (Run, error)
	// ResolveRun submits an idempotent request to release an uncertain slot.
	ResolveRun(ctx context.Context, request ResolveRunRequest) (Run, error)
}
