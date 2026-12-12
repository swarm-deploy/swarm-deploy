package outbox

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

const alertIDPayloadPath = "$.alert.id"

const defaultStatusSampleLimit = 10

const (
	statusProblemPriorityFailed = iota
	statusProblemPriorityProcessing
	statusProblemPriorityPending
)

// StatusSnapshot is a bounded operational snapshot of retained Outbox work.
type StatusSnapshot struct {
	// ObservedAt is the time used to classify due work and expired leases.
	ObservedAt time.Time
	// Publications is the number of retained Outbox publications.
	Publications int
	// Deliveries contains retained delivery counts by operational state.
	Deliveries StatusDeliveryCounts
	// OldestRetainedAt is the oldest retained publication time.
	OldestRetainedAt *time.Time
	// OldestDueAt is the earliest time a currently due delivery became available.
	OldestDueAt *time.Time
	// OldestFailedAt is the earliest update time among terminal failures.
	OldestFailedAt *time.Time
	// ProblemGroups contains bounded aggregates for deliveries requiring attention.
	ProblemGroups []StatusProblemGroup
	// Samples contains bounded individual deliveries requiring attention.
	Samples []StatusProblemSample
	// ProblemGroupsTruncated reports that additional sanitized destination groups were omitted.
	ProblemGroupsTruncated bool
	// SamplesTruncated reports that additional individual problem deliveries were omitted.
	SamplesTruncated bool
}

// StatusDeliveryCounts contains retained delivery counters.
type StatusDeliveryCounts struct {
	// Total is the total number of retained deliveries.
	Total int
	// Pending is the number of deliveries waiting for an attempt.
	Pending int
	// Due is the number of pending deliveries whose available time has passed.
	Due int
	// StaleDue is the number of due deliveries that have remained available for at least one default lease.
	StaleDue int
	// ScheduledRetry is the number of retrying deliveries waiting for their backoff to expire.
	ScheduledRetry int
	// Processing is the number of leased deliveries.
	Processing int
	// ExpiredLeases is the number of processing deliveries whose lease has expired.
	ExpiredLeases int
	// Delivered is the number of acknowledged siblings retained by unfinished deliveries.
	Delivered int
	// Failed is the number of terminal failures requiring replay or discard.
	Failed int
}

// StatusProblemGroup aggregates problem deliveries by safe destination class.
type StatusProblemGroup struct {
	// Destination identifies a safe destination class without recipient identities.
	Destination string
	// EventType identifies the safe event type.
	EventType events.TypeName
	// Status identifies the persisted delivery state.
	Status DeliveryStatus
	// LastError is the persisted stable failure code.
	LastError string
	// Count is the number of matching deliveries.
	Count int
	// MaxAttempts is the largest claim count among matching deliveries.
	MaxAttempts int
	// OldestOccurredAt is the oldest matching publication time.
	OldestOccurredAt time.Time
}

// StatusProblemSample is one retained delivery requiring attention.
type StatusProblemSample struct {
	// EventID identifies the retained publication.
	EventID string
	// Destination identifies a safe destination class without recipient identities.
	Destination string
	// EventType identifies the safe event type.
	EventType events.TypeName
	// Status identifies the persisted delivery state.
	Status DeliveryStatus
	// Attempts is the number of times this delivery was claimed.
	Attempts int
	// LastError is the persisted stable failure code.
	LastError string
	// OccurredAt is the publication time.
	OccurredAt time.Time
	// UpdatedAt is the last persisted delivery update time.
	UpdatedAt time.Time
}

type statusSnapshotRow struct {
	Publications   int           `db:"publications"`
	Total          int           `db:"total"`
	Pending        int           `db:"pending"`
	Due            int           `db:"due"`
	StaleDue       int           `db:"stale_due"`
	ScheduledRetry int           `db:"scheduled_retry"`
	Processing     int           `db:"processing"`
	ExpiredLeases  int           `db:"expired_leases"`
	Delivered      int           `db:"delivered"`
	Failed         int           `db:"failed"`
	OldestRetained sql.NullInt64 `db:"oldest_retained"`
	OldestDue      sql.NullInt64 `db:"oldest_due"`
	OldestFailed   sql.NullInt64 `db:"oldest_failed"`
	Groups         string        `db:"groups"`
	Samples        string        `db:"samples"`
}

type statusProblemGroupRow struct {
	Destination           string          `json:"destination"`
	EventType             events.TypeName `json:"event_type"`
	Status                DeliveryStatus  `json:"status"`
	LastError             string          `json:"last_error"`
	Count                 int             `json:"count"`
	MaxAttempts           int             `json:"max_attempts"`
	OldestOccurredAtNanos int64           `json:"oldest_occurred_at"`
}

type statusProblemSampleRow struct {
	EventID     string          `json:"event_id"`
	Destination string          `json:"destination"`
	EventType   events.TypeName `json:"event_type"`
	Status      DeliveryStatus  `json:"status"`
	Attempts    int             `json:"attempts"`
	LastError   string          `json:"last_error"`
	OccurredAt  int64           `json:"occurred_at"`
	UpdatedAt   int64           `json:"updated_at"`
}

// InspectStatus reads one consistent, bounded snapshot without decoding event payloads or locking the writer.
func (r *Repository) InspectStatus(ctx context.Context, now time.Time, sampleLimit int) (StatusSnapshot, error) {
	now = now.UTC()
	if sampleLimit <= 0 {
		sampleLimit = defaultStatusSampleLimit
	}

	query, args, err := r.statusQuery(now, sampleLimit).ToSQL()
	if err != nil {
		return StatusSnapshot{}, fmt.Errorf("build outbox status query: %w", err)
	}
	var row statusSnapshotRow
	if err = r.db.Get(ctx, &row, query, args...); err != nil {
		return StatusSnapshot{}, fmt.Errorf("read outbox status: %w", err)
	}
	return row.snapshot(now, sampleLimit)
}

func (row statusSnapshotRow) snapshot(now time.Time, limit int) (StatusSnapshot, error) {
	var groups []statusProblemGroupRow
	if err := json.Unmarshal([]byte(row.Groups), &groups); err != nil {
		return StatusSnapshot{}, fmt.Errorf("decode outbox problem groups: %w", err)
	}
	var samples []statusProblemSampleRow
	if err := json.Unmarshal([]byte(row.Samples), &samples); err != nil {
		return StatusSnapshot{}, fmt.Errorf("decode outbox problem samples: %w", err)
	}
	snapshot := StatusSnapshot{
		ObservedAt: now, Publications: row.Publications,
		Deliveries: StatusDeliveryCounts{
			Total: row.Total, Pending: row.Pending, Due: row.Due, StaleDue: row.StaleDue,
			ScheduledRetry: row.ScheduledRetry, Processing: row.Processing,
			ExpiredLeases: row.ExpiredLeases, Delivered: row.Delivered, Failed: row.Failed,
		},
		OldestRetainedAt: statusTimePointer(row.OldestRetained),
		OldestDueAt:      statusTimePointer(row.OldestDue), OldestFailedAt: statusTimePointer(row.OldestFailed),
		ProblemGroups: []StatusProblemGroup{}, Samples: []StatusProblemSample{},
		ProblemGroupsTruncated: len(groups) > limit, SamplesTruncated: len(samples) > limit,
	}
	for _, group := range groups[:min(len(groups), limit)] {
		snapshot.ProblemGroups = append(snapshot.ProblemGroups, StatusProblemGroup{
			Destination: group.Destination, EventType: group.EventType, Status: group.Status,
			LastError: group.LastError, Count: group.Count, MaxAttempts: group.MaxAttempts,
			OldestOccurredAt: time.Unix(0, group.OldestOccurredAtNanos).UTC(),
		})
	}
	for _, sample := range samples[:min(len(samples), limit)] {
		snapshot.Samples = append(snapshot.Samples, StatusProblemSample{
			EventID: sample.EventID, Destination: sample.Destination, EventType: sample.EventType,
			Status: sample.Status, Attempts: sample.Attempts, LastError: sample.LastError,
			OccurredAt: time.Unix(0, sample.OccurredAt).UTC(), UpdatedAt: time.Unix(0, sample.UpdatedAt).UTC(),
		})
	}
	return snapshot, nil
}

func statusTimePointer(value sql.NullInt64) *time.Time {
	if !value.Valid {
		return nil
	}
	result := time.Unix(0, value.Int64).UTC()
	return &result
}

func (r *Repository) statusQuery(now time.Time, limit int) *goqu.SelectDataset {
	// Both bounded detail arrays and the aggregates are evaluated by one SELECT, so
	// concurrent claims, acknowledgements and failures cannot mix database snapshots.
	problems := r.db.Dialect().From(goqu.T("outbox_deliveries").As("d")).
		Join(goqu.T("outbox_events").As("e"), goqu.On(goqu.I("e.id").Eq(goqu.I("d.event_id")))).
		Select(
			goqu.I("d.event_id"), goqu.I("d.subscription_id"), statusDestination().As("destination"),
			goqu.I("e.event_type"), goqu.I("d.status"), goqu.I("d.attempts"),
			goqu.COALESCE(goqu.I("d.last_error"), "").As("last_error"),
			goqu.I("e.occurred_at"), goqu.I("d.updated_at"),
		).
		Where(statusProblemCondition(now))
	groups := r.statusProblemGroups(limit)
	samples := r.statusProblemSamples(limit)
	return r.statusCounts(now).With("problems", problems).SelectAppend(
		groups.As("groups"), samples.As("samples"),
	)
}

func (r *Repository) statusCounts(now time.Time) *goqu.SelectDataset {
	status := goqu.I("d.status")
	availableAt := goqu.I("d.available_at")
	leaseUntil := goqu.I("d.lease_until")
	attempts := goqu.I("d.attempts")
	pending := status.Eq(DeliveryStatusPending)
	due := goqu.And(pending, availableAt.Lte(now))
	staleDue := goqu.And(pending, availableAt.Lte(now.Add(-defaultLease)))
	scheduledRetry := goqu.And(pending, attempts.Gt(0), availableAt.Gt(now))
	processing := status.Eq(DeliveryStatusProcessing)

	count := func(condition exp.Expression, alias string) exp.AliasedExpression {
		return goqu.COALESCE(goqu.SUM(goqu.Case().When(condition, 1).Else(0)), 0).As(alias)
	}
	return r.db.Dialect().From(goqu.T("outbox_deliveries").As("d")).Prepared(true).
		Join(goqu.T("outbox_events").As("e"), goqu.On(goqu.I("e.id").Eq(goqu.I("d.event_id")))).
		Select(
			goqu.L("COUNT(DISTINCT ?)", goqu.I("e.id")).As("publications"),
			goqu.COUNT("*").As("total"),
			count(pending, "pending"), count(due, "due"), count(staleDue, "stale_due"),
			count(scheduledRetry, "scheduled_retry"), count(processing, "processing"),
			count(goqu.And(processing, leaseUntil.Lte(now)), "expired_leases"),
			count(status.Eq(DeliveryStatusDelivered), "delivered"),
			count(status.Eq(DeliveryStatusFailed), "failed"),
			goqu.MIN(goqu.I("e.occurred_at")).As("oldest_retained"),
			goqu.MIN(goqu.Case().When(due, availableAt)).As("oldest_due"),
			goqu.MIN(goqu.Case().When(status.Eq(DeliveryStatusFailed), goqu.I("d.updated_at"))).As("oldest_failed"),
		)
}

func statusProblemCondition(now time.Time) exp.Expression {
	return goqu.Or(
		goqu.I("d.status").Eq(DeliveryStatusFailed),
		goqu.And(goqu.I("d.status").Eq(DeliveryStatusProcessing), goqu.I("d.lease_until").Lte(now)),
		goqu.And(goqu.I("d.status").Eq(DeliveryStatusPending), goqu.I("d.available_at").Lte(now.Add(-defaultLease))),
	)
}

func statusProblemPriority() exp.CaseExpression {
	return goqu.Case().
		When(goqu.I("status").Eq(DeliveryStatusFailed), statusProblemPriorityFailed).
		When(goqu.I("status").Eq(DeliveryStatusProcessing), statusProblemPriorityProcessing).
		Else(statusProblemPriorityPending)
}

func (r *Repository) statusProblemGroups(limit int) *goqu.SelectDataset {
	// Group by the public key before limiting: many physical recipients can share
	// a destination class, and every returned group's counts must remain complete.
	groups := r.db.Dialect().From("problems").Select(
		goqu.I("destination"), goqu.I("event_type"), goqu.I("status"), goqu.I("last_error"),
		goqu.COUNT("*").As("count"), goqu.MAX(goqu.I("attempts")).As("max_attempts"),
		goqu.MIN(goqu.I("occurred_at")).As("oldest_occurred_at"),
	).
		GroupBy("destination", "event_type", "status", "last_error").
		Order(statusProblemPriority().Asc(), goqu.I("oldest_occurred_at").Asc(),
			goqu.I("destination").Asc(), goqu.I("event_type").Asc(), goqu.I("last_error").Asc()).
		Limit(uint(limit + 1))
	return r.db.Dialect().From(groups.As("bounded_groups")).Select(goqu.Func("json_group_array", goqu.Func("json_object",
		"destination", goqu.I("destination"), "event_type", goqu.I("event_type"),
		"status", goqu.I("status"), "last_error", goqu.I("last_error"),
		"count", goqu.I("count"), "max_attempts", goqu.I("max_attempts"),
		"oldest_occurred_at", goqu.I("oldest_occurred_at"),
	)))
}

func (r *Repository) statusProblemSamples(limit int) *goqu.SelectDataset {
	samples := r.db.Dialect().From("problems").Select(
		"event_id", "destination", "event_type", "status", "attempts", "last_error", "occurred_at", "updated_at",
	).
		Order(statusProblemPriority().Asc(), goqu.I("occurred_at").Asc(),
			goqu.I("event_id").Asc(), goqu.I("subscription_id").Asc()).
		Limit(uint(limit + 1))
	return r.db.Dialect().From(samples.As("bounded_samples")).Select(goqu.Func("json_group_array", goqu.Func("json_object",
		"event_id", goqu.I("event_id"), "destination", goqu.I("destination"),
		"event_type", goqu.I("event_type"), "status", goqu.I("status"),
		"attempts", goqu.I("attempts"), "last_error", goqu.I("last_error"),
		"occurred_at", goqu.I("occurred_at"), "updated_at", goqu.I("updated_at"),
	)))
}

func statusDestination() exp.CaseExpression {
	subscription := goqu.I("d.subscription_id")
	return goqu.Case().
		When(subscription.Eq("event-history"), "event_history").
		When(subscription.Eq("event-metrics"), "event_metrics").
		When(subscription.Eq("alert-management"), "alert_management").
		When(subscription.Eq("release-management"), "release_management").
		When(subscription.Eq("recommendations"), "recommendations").
		When(subscription.Eq("gitops-runtime"), "gitops_runtime").
		When(subscription.Eq("service-metadata"), "service_catalog").
		When(subscription.Eq("assistant-rag-index"), "assistant_rag").
		When(goqu.Func("substr", subscription, 1, len("alert:telegram:")).Eq("alert:telegram:"), "alert_notification").
		When(goqu.Func("substr", subscription, 1, len("notification:")).Eq("notification:"), "event_notification").
		Else("other")
}

// ListFilter restricts retained outbox publications.
type ListFilter struct {
	// EventType restricts results to one event type; empty means all event types.
	EventType events.TypeName
}

// ListDeliveriesFilter restricts retained outbox deliveries.
type ListDeliveriesFilter struct {
	// SubscriptionIDPrefix restricts results to subscription IDs with this prefix.
	SubscriptionIDPrefix string
	// Statuses restricts results to the supplied delivery states; empty means all states.
	Statuses []DeliveryStatus
}

// ListPublications returns retained publications in durable publication order.
func (r *Repository) ListPublications(ctx context.Context, filter ListFilter) ([]Publication, error) {
	dataset := r.db.Dialect().From("outbox_events").Prepared(true).
		Select("id", "event_type", "schema_version", "payload", "occurred_at", "sequence", "traceparent").
		Order(goqu.I("sequence").Asc())
	if filter.EventType != "" {
		dataset = dataset.Where(goqu.Ex{"event_type": filter.EventType})
	}

	query, args, err := dataset.ToSQL()
	if err != nil {
		return nil, fmt.Errorf("build query: %w", err)
	}

	rows := []publicationRow{}
	if err = r.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, err
	}

	publications := make([]Publication, 0, len(rows))
	for _, row := range rows {
		publication, decodeErr := row.publication()
		if decodeErr != nil {
			return nil, decodeErr
		}
		publications = append(publications, publication)
	}

	return publications, nil
}

// ListDeliveries returns retained deliveries matching filter.
func (r *Repository) ListDeliveries(ctx context.Context, filter ListDeliveriesFilter) ([]Delivery, error) {
	dataset := r.db.Dialect().From(goqu.T("outbox_deliveries").As("d")).Prepared(true).
		Join(goqu.T("outbox_events").As("e"), goqu.On(goqu.I("e.id").Eq(goqu.I("d.event_id")))).
		Select(
			goqu.I("d.event_id"), goqu.I("d.subscription_id"), goqu.I("e.event_type"),
			goqu.I("d.status"), goqu.I("d.attempts"),
			goqu.COALESCE(goqu.I("d.last_error"), "").As("last_error"),
		).
		Order(goqu.I("d.updated_at").Asc(), goqu.I("d.event_id").Asc(), goqu.I("d.subscription_id").Asc())
	if filter.SubscriptionIDPrefix != "" {
		dataset = dataset.Where(goqu.L(
			"substr(d.subscription_id, 1, ?) = ?", len(filter.SubscriptionIDPrefix), filter.SubscriptionIDPrefix,
		))
	}
	if len(filter.Statuses) > 0 {
		statuses := make([]any, 0, len(filter.Statuses))
		for _, status := range filter.Statuses {
			statuses = append(statuses, status)
		}
		dataset = dataset.Where(goqu.I("d.status").In(statuses...))
	}

	query, args, err := dataset.ToSQL()
	if err != nil {
		return nil, fmt.Errorf("build query: %w", err)
	}

	deliveries := []Delivery{}
	if err = r.db.Select(ctx, &deliveries, query, args...); err != nil {
		return nil, err
	}
	return deliveries, nil
}

// AlertOpeningRecipients returns the recipients from a retained AlertOpened publication.
func (r *Repository) AlertOpeningRecipients(
	ctx context.Context, alertID string,
) ([]events.AlertRecipient, bool, error) {
	var row publicationRow
	query, args, err := r.db.Dialect().From("outbox_events").Prepared(true).
		Select("id", "event_type", "schema_version", "payload", "occurred_at", "sequence", "traceparent").
		Where(
			goqu.Ex{"event_type": events.TypeNameAlertOpened},
			goqu.Func("json_extract", goqu.I("payload"), alertIDPayloadPath).Eq(alertID),
		).
		Order(goqu.I("sequence").Asc()).
		Limit(1).
		ToSQL()
	if err != nil {
		return nil, false, fmt.Errorf("build alert opening query: %w", err)
	}
	if err = r.db.Get(ctx, &row, query, args...); errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	publication, err := row.publication()
	if err != nil {
		return nil, false, err
	}
	event, ok := publication.Envelope.Event.(*events.AlertOpened)
	if !ok {
		return nil, false, errors.Join(ErrInvalidPayload, fmt.Errorf(
			"expected AlertOpened publication, got %T", publication.Envelope.Event,
		))
	}
	return event.Recipients, true, nil
}

// RetainedAlertLifecycleIDs returns alert IDs that still have an AlertOpened or AlertResolved publication.
func (r *Repository) RetainedAlertLifecycleIDs(
	ctx context.Context, alertIDs []string,
) (map[string]bool, error) {
	retained := make(map[string]bool)
	if len(alertIDs) == 0 {
		return retained, nil
	}
	// A retained publication protects its link even if its schema cannot be decoded.
	alertID := goqu.Func("json_extract", goqu.I("payload"), alertIDPayloadPath)
	query, args, err := r.db.Dialect().From("outbox_events").Prepared(true).
		Select(alertID).Distinct().
		Where(
			goqu.I("event_type").In(events.TypeNameAlertOpened, events.TypeNameAlertResolved),
			alertID.In(alertIDs),
		).
		ToSQL()
	if err != nil {
		return nil, fmt.Errorf("build retained alert lifecycle query: %w", err)
	}
	var retainedIDs []string
	if err = r.db.Select(ctx, &retainedIDs, query, args...); err != nil {
		return nil, err
	}
	for _, id := range retainedIDs {
		retained[id] = true
	}
	return retained, nil
}
