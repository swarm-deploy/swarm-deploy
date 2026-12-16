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

// Launcher provides read-only Cron history alongside manual job launch by Swarm service ID.
type Launcher interface {
	Reader
	// StartServiceRun submits a manual launch by its current Swarm service ID.
	StartServiceRun(ctx context.Context, serviceID, actor, idempotencyKey string) (string, error)
}

// Client provides the Cron operations used by the HTTP server.
type Client interface {
	// ListServiceRuns returns a page of service history with the first artifact page per run.
	ListServiceRuns(ctx context.Context, serviceName, stackName, cursor string) (ServiceRunsResult, error)
	// ListRunArtifacts returns a filtered page of a run's projected artifacts.
	ListRunArtifacts(ctx context.Context, runID string, query ArtifactsQuery) (ListArtifactsResult, error)
	// StartServiceRun submits a manual launch by its current Swarm service ID.
	StartServiceRun(ctx context.Context, serviceID, actor, idempotencyKey string) (string, error)
}
