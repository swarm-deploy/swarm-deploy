package tools

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
)

// CronJobStartRequest holds the backend-approved target and idempotency key for starting a Cron job.
type CronJobStartRequest struct {
	// JobID is the stable controller job identifier.
	JobID string `json:"job_id"`
	// Stack is the Swarm stack name, empty for standalone services.
	Stack string `json:"stack,omitempty"`
	// Service is the Compose or short Swarm service name.
	Service string `json:"service"`
	// ServiceName is the full Swarm service name.
	ServiceName string `json:"service_name"`
	// ServiceID is the current Swarm service ID approved for launch.
	ServiceID string `json:"service_id"`
	// IdempotencyKey identifies this launch attempt across retries.
	IdempotencyKey string `json:"idempotency_key"`
}

// CronJobStartResult describes the accepted manual launch of a scheduled Cron job.
type CronJobStartResult struct {
	// RunID is the accepted controller run identifier.
	RunID string `json:"run_id"`
	// JobID is the owning controller job identifier.
	JobID string `json:"job_id"`
	// Stack is the Swarm stack name, empty for standalone services.
	Stack string `json:"stack,omitempty"`
	// Service is the Compose or short Swarm service name.
	Service string `json:"service"`
	// ServiceName is the full Swarm service name.
	ServiceName string `json:"service_name"`
	// HistoryURL opens the Realtime run history drawer for the service.
	HistoryURL string `json:"history_url"`
}

type cronJobStart struct {
	launcher CronLauncher
	basePath string
}

func newCronJobStart(launcher CronLauncher, basePath string) *cronJobStart {
	return &cronJobStart{launcher: launcher, basePath: strings.TrimRight(basePath, "/")}
}

// Definition returns tool metadata visible to the executor and operations flow.
func (s *cronJobStart) Definition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name:        config.AssistantToolNameCronJobStart,
		Writable:    true,
		Terminal:    true,
		Description: "Starts a manual run of a scheduled Cron job by its current Swarm service ID.",
		Request:     CronJobStartRequest{},
	}
}

// Execute runs cron_job_start using the approved Swarm service ID and caller identity.
func (s *cronJobStart) Execute(ctx context.Context, req routing.Request) (routing.Response, error) {
	parsed, err := convertRequestPayload[CronJobStartRequest](req.Payload)
	if err != nil {
		return routing.Response{}, err
	}
	parsed.JobID = strings.TrimSpace(parsed.JobID)
	parsed.Stack = strings.TrimSpace(parsed.Stack)
	parsed.Service = strings.TrimSpace(parsed.Service)
	parsed.ServiceName = strings.TrimSpace(parsed.ServiceName)
	parsed.ServiceID = strings.TrimSpace(parsed.ServiceID)
	parsed.IdempotencyKey = strings.TrimSpace(parsed.IdempotencyKey)

	if parsed.ServiceID == "" {
		return routing.Response{}, errors.New("service_id is required")
	}
	if parsed.Service == "" {
		return routing.Response{}, errors.New("service is required")
	}
	if parsed.IdempotencyKey == "" {
		return routing.Response{}, errors.New("idempotency_key is required")
	}

	var actor string
	if user, ok := security.UserFromContext(ctx); ok {
		actor = strings.TrimSpace(user.Name)
	}
	slog.InfoContext(ctx, "cron mutation attempted",
		slog.String("operation", "start"),
		slog.String("source", "assistant"),
		slog.String("job_id", parsed.JobID),
		slog.String("service_id", parsed.ServiceID),
	)

	runID, err := s.launcher.StartServiceRun(ctx, parsed.ServiceID, actor, parsed.IdempotencyKey)
	if err != nil {
		slog.WarnContext(ctx, "cron mutation rejected",
			slog.String("operation", "start"),
			slog.String("source", "assistant"),
			slog.String("job_id", parsed.JobID),
			slog.Any("err", err),
		)
		return routing.Response{}, err
	}

	return routing.Response{Payload: CronJobStartResult{
		RunID:       runID,
		JobID:       parsed.JobID,
		Stack:       parsed.Stack,
		Service:     parsed.Service,
		ServiceName: parsed.ServiceName,
		HistoryURL:  cronHistoryURL(s.basePath, parsed.Stack, parsed.Service),
	}}, nil
}

func cronHistoryURL(basePath, stack, service string) string {
	query := url.Values{}
	query.Set("cronHistory", "1")
	query.Set("service", service)
	if stack != "" {
		query.Set("stack", stack)
	}
	return strings.TrimRight(basePath, "/") + "/realtime?" + query.Encode()
}
