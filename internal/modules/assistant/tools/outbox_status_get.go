package tools

import (
	"context"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
)

const outboxStatusSampleLimit = 10

// OutboxStatusGet returns safe, bounded delivery diagnostics for the durable event Outbox.
type OutboxStatusGet struct {
	outbox *outbox.Repository
	now    func() time.Time
}

type outboxStatusResponse struct {
	ObservedAt             time.Time                   `json:"observed_at"`
	Status                 string                      `json:"status"`
	Queue                  outboxStatusQueue           `json:"queue"`
	Oldest                 outboxStatusOldest          `json:"oldest"`
	Findings               []outboxStatusFinding       `json:"findings"`
	ProblemGroups          []outboxStatusProblemGroup  `json:"problem_groups"`
	ProblemGroupsTruncated bool                        `json:"problem_groups_truncated"`
	Samples                []outboxStatusProblemSample `json:"samples"`
	SamplesTruncated       bool                        `json:"samples_truncated"`
}

type outboxStatusQueue struct {
	Publications   int `json:"publications"`
	Deliveries     int `json:"deliveries"`
	Pending        int `json:"pending"`
	Due            int `json:"due"`
	StaleDue       int `json:"stale_due"`
	ScheduledRetry int `json:"scheduled_retry"`
	Processing     int `json:"processing"`
	ExpiredLeases  int `json:"expired_leases"`
	Delivered      int `json:"delivered"`
	Failed         int `json:"failed"`
}

type outboxStatusOldest struct {
	RetainedEventAt *time.Time `json:"retained_event_at,omitempty"`
	DueAt           *time.Time `json:"due_at,omitempty"`
	DueAgeSeconds   *int64     `json:"due_age_seconds,omitempty"`
	FailedAt        *time.Time `json:"failed_at,omitempty"`
}

type outboxStatusFinding struct {
	Code             string `json:"code"`
	Severity         string `json:"severity"`
	Count            int    `json:"count"`
	OldestAgeSeconds *int64 `json:"oldest_age_seconds,omitempty"`
}

type outboxStatusProblemGroup struct {
	Destination      string                `json:"destination"`
	EventType        events.TypeName       `json:"event_type"`
	Status           outbox.DeliveryStatus `json:"status"`
	Count            int                   `json:"count"`
	MaxAttempts      int                   `json:"max_attempts"`
	LastError        string                `json:"last_error,omitempty"`
	OldestOccurredAt time.Time             `json:"oldest_occurred_at"`
}

type outboxStatusProblemSample struct {
	EventID     string                `json:"event_id"`
	EventType   events.TypeName       `json:"event_type"`
	Destination string                `json:"destination"`
	Status      outbox.DeliveryStatus `json:"status"`
	Attempts    int                   `json:"attempts"`
	LastError   string                `json:"last_error,omitempty"`
	OccurredAt  time.Time             `json:"occurred_at"`
	UpdatedAt   time.Time             `json:"updated_at"`
}

// NewOutboxStatusGet creates the outbox_status_get tool.
func NewOutboxStatusGet(repository *outbox.Repository) *OutboxStatusGet {
	return &OutboxStatusGet{outbox: repository, now: time.Now}
}

// Definition returns tool metadata visible to the model.
func (g *OutboxStatusGet) Definition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name:                  config.AssistantToolNameOutboxStatusGet,
		Category:              "platform",
		IncidentInvestigation: true,
		Description: "Returns a safe bounded snapshot of swarm-deploy durable Outbox delivery health. " +
			"Use it to investigate delayed or missing events and notifications. It reports queue counts, stale due work, " +
			"expired leases, terminal failures, sanitized destination classes, and stable error codes. " +
			"It is a point-in-time snapshot and does not prove that the queue is growing or that worker goroutines are alive.",
		ParametersJSONSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Request: struct{}{},
	}
}

// Execute runs the outbox_status_get tool.
func (g *OutboxStatusGet) Execute(ctx context.Context, _ routing.Request) (routing.Response, error) {
	snapshot, err := g.outbox.InspectStatus(ctx, g.now().UTC(), outboxStatusSampleLimit)
	if err != nil {
		return routing.Response{}, err
	}
	return routing.Response{Payload: mapOutboxStatus(snapshot)}, nil
}

func mapOutboxStatus(snapshot outbox.StatusSnapshot) outboxStatusResponse {
	response := outboxStatusResponse{
		ObservedAt: snapshot.ObservedAt,
		Status:     outboxStatusHealthy,
		Queue: outboxStatusQueue{
			Publications: snapshot.Publications,
			Deliveries:   snapshot.Deliveries.Total, Pending: snapshot.Deliveries.Pending,
			Due: snapshot.Deliveries.Due, StaleDue: snapshot.Deliveries.StaleDue,
			ScheduledRetry: snapshot.Deliveries.ScheduledRetry,
			Processing:     snapshot.Deliveries.Processing, ExpiredLeases: snapshot.Deliveries.ExpiredLeases,
			Delivered: snapshot.Deliveries.Delivered, Failed: snapshot.Deliveries.Failed,
		},
		Oldest: outboxStatusOldest{
			RetainedEventAt: snapshot.OldestRetainedAt,
			DueAt:           snapshot.OldestDueAt,
			DueAgeSeconds:   ageSeconds(snapshot.ObservedAt, snapshot.OldestDueAt),
			FailedAt:        snapshot.OldestFailedAt,
		},
		Findings:               []outboxStatusFinding{},
		ProblemGroups:          mapOutboxProblemGroups(snapshot.ProblemGroups),
		ProblemGroupsTruncated: snapshot.ProblemGroupsTruncated,
		Samples:                mapOutboxProblemSamples(snapshot.Samples),
		SamplesTruncated:       snapshot.SamplesTruncated,
	}
	if snapshot.Deliveries.Failed > 0 {
		response.Status = outboxStatusFailing
		response.Findings = append(response.Findings, outboxStatusFinding{
			Code: "terminal_delivery_failed", Severity: "critical", Count: snapshot.Deliveries.Failed,
		})
	}
	if snapshot.Deliveries.ExpiredLeases > 0 {
		if response.Status == outboxStatusHealthy {
			response.Status = outboxStatusDegraded
		}
		response.Findings = append(response.Findings, outboxStatusFinding{
			Code: "delivery_lease_expired", Severity: "warning", Count: snapshot.Deliveries.ExpiredLeases,
		})
	}
	if snapshot.Deliveries.StaleDue > 0 {
		if response.Status == outboxStatusHealthy {
			response.Status = outboxStatusDegraded
		}
		response.Findings = append(response.Findings, outboxStatusFinding{
			Code: "delivery_backlog_stalled", Severity: "warning", Count: snapshot.Deliveries.StaleDue,
			OldestAgeSeconds: ageSeconds(snapshot.ObservedAt, snapshot.OldestDueAt),
		})
	}
	return response
}

const (
	outboxStatusHealthy  = "healthy"
	outboxStatusDegraded = "degraded"
	outboxStatusFailing  = "failing"
)

func ageSeconds(observedAt time.Time, value *time.Time) *int64 {
	if value == nil {
		return nil
	}
	age := observedAt.Sub(*value)
	if age < 0 {
		age = 0
	}
	seconds := int64(age / time.Second)
	return &seconds
}

func mapOutboxProblemGroups(groups []outbox.StatusProblemGroup) []outboxStatusProblemGroup {
	result := make([]outboxStatusProblemGroup, 0, len(groups))
	for _, group := range groups {
		result = append(result, outboxStatusProblemGroup{
			Destination: group.Destination, EventType: group.EventType, Status: group.Status,
			Count: group.Count, MaxAttempts: group.MaxAttempts, LastError: group.LastError,
			OldestOccurredAt: group.OldestOccurredAt,
		})
	}
	return result
}

func mapOutboxProblemSamples(samples []outbox.StatusProblemSample) []outboxStatusProblemSample {
	result := make([]outboxStatusProblemSample, 0, len(samples))
	for _, sample := range samples {
		result = append(result, outboxStatusProblemSample{
			EventID: sample.EventID, EventType: sample.EventType,
			Destination: sample.Destination, Status: sample.Status,
			Attempts: sample.Attempts, LastError: sample.LastError,
			OccurredAt: sample.OccurredAt, UpdatedAt: sample.UpdatedAt,
		})
	}
	return result
}
