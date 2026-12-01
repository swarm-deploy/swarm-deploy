package outbox

import (
	"context"
	"database/sql"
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
	// ProblemGroupsTruncated reports that additional raw subscription groups were omitted.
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

// StatusProblemGroup aggregates one raw subscription's problem deliveries.
type StatusProblemGroup struct {
	// SubscriptionID identifies the durable destination. Consumers must sanitize it before user-facing output.
	SubscriptionID string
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
	// SubscriptionID identifies the durable destination. Consumers must sanitize it before user-facing output.
	SubscriptionID string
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

type statusCountsRow struct {
	Publications   int `db:"publications"`
	Total          int `db:"total"`
	Pending        int `db:"pending"`
	Due            int `db:"due"`
	StaleDue       int `db:"stale_due"`
	ScheduledRetry int `db:"scheduled_retry"`
	Processing     int `db:"processing"`
	ExpiredLeases  int `db:"expired_leases"`
	Delivered      int `db:"delivered"`
	Failed         int `db:"failed"`
}

type statusProblemGroupRow struct {
	SubscriptionID        string          `db:"subscription_id"`
	EventType             events.TypeName `db:"event_type"`
	Status                DeliveryStatus  `db:"status"`
	LastError             string          `db:"last_error"`
	Count                 int             `db:"count"`
	MaxAttempts           int             `db:"max_attempts"`
	OldestOccurredAtNanos int64           `db:"oldest_occurred_at"`
}

type statusProblemSampleRow struct {
	EventID        string          `db:"event_id"`
	SubscriptionID string          `db:"subscription_id"`
	EventType      events.TypeName `db:"event_type"`
	Status         DeliveryStatus  `db:"status"`
	Attempts       int             `db:"attempts"`
	LastError      string          `db:"last_error"`
	OccurredAt     time.Time       `db:"occurred_at"`
	UpdatedAt      time.Time       `db:"updated_at"`
}

// InspectStatus returns bounded queue state without decoding or exposing event payloads.
func (r *Repository) InspectStatus(ctx context.Context, now time.Time, sampleLimit int) (StatusSnapshot, error) {
	now = now.UTC()
	if sampleLimit <= 0 {
		sampleLimit = defaultStatusSampleLimit
	}

	snapshot := StatusSnapshot{ObservedAt: now}
	counts, err := r.statusCounts(ctx, now)
	if err != nil {
		return StatusSnapshot{}, fmt.Errorf("read outbox status counts: %w", err)
	}
	snapshot.Publications = counts.Publications
	snapshot.Deliveries = StatusDeliveryCounts{
		Total: counts.Total, Pending: counts.Pending, Due: counts.Due, StaleDue: counts.StaleDue,
		ScheduledRetry: counts.ScheduledRetry, Processing: counts.Processing,
		ExpiredLeases: counts.ExpiredLeases, Delivered: counts.Delivered, Failed: counts.Failed,
	}

	oldest, found, err := r.oldestStatusTime(ctx, "outbox_events", "occurred_at", nil)
	if err != nil {
		return StatusSnapshot{}, fmt.Errorf("read oldest retained outbox publication: %w", err)
	}
	if found {
		snapshot.OldestRetainedAt = statusTimePointer(oldest)
	}
	due := goqu.And(goqu.I("status").Eq(DeliveryStatusPending), goqu.I("available_at").Lte(now))
	oldest, found, err = r.oldestStatusTime(
		ctx, "outbox_deliveries", "available_at", due,
	)
	if err != nil {
		return StatusSnapshot{}, fmt.Errorf("read oldest due outbox delivery: %w", err)
	}
	if found {
		snapshot.OldestDueAt = statusTimePointer(oldest)
	}
	oldest, found, err = r.oldestStatusTime(
		ctx, "outbox_deliveries", "updated_at", goqu.I("status").Eq(DeliveryStatusFailed),
	)
	if err != nil {
		return StatusSnapshot{}, fmt.Errorf("read oldest failed outbox delivery: %w", err)
	}
	if found {
		snapshot.OldestFailedAt = statusTimePointer(oldest)
	}

	groups, truncated, err := r.statusProblemGroups(ctx, now, sampleLimit)
	if err != nil {
		return StatusSnapshot{}, fmt.Errorf("read outbox problem groups: %w", err)
	}
	snapshot.ProblemGroups, snapshot.ProblemGroupsTruncated = groups, truncated
	samples, truncated, err := r.statusProblemSamples(ctx, now, sampleLimit)
	if err != nil {
		return StatusSnapshot{}, fmt.Errorf("read outbox problem samples: %w", err)
	}
	snapshot.Samples, snapshot.SamplesTruncated = samples, truncated
	return snapshot, nil
}

func statusTimePointer(value time.Time) *time.Time { return &value }

func (r *Repository) statusCounts(ctx context.Context, now time.Time) (statusCountsRow, error) {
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
	query, args, err := r.db.Dialect().From(goqu.T("outbox_deliveries").As("d")).Prepared(true).
		Join(goqu.T("outbox_events").As("e"), goqu.On(goqu.I("e.id").Eq(goqu.I("d.event_id")))).
		Select(
			goqu.L("COUNT(DISTINCT ?)", goqu.I("e.id")).As("publications"),
			goqu.COUNT("*").As("total"),
			count(pending, "pending"),
			count(due, "due"),
			count(staleDue, "stale_due"),
			count(scheduledRetry, "scheduled_retry"),
			count(processing, "processing"),
			count(goqu.And(processing, leaseUntil.Lte(now)), "expired_leases"),
			count(status.Eq(DeliveryStatusDelivered), "delivered"),
			count(status.Eq(DeliveryStatusFailed), "failed"),
		).
		ToSQL()
	if err != nil {
		return statusCountsRow{}, fmt.Errorf("build query: %w", err)
	}
	var row statusCountsRow
	if err = r.db.Get(ctx, &row, query, args...); err != nil {
		return statusCountsRow{}, err
	}
	return row, nil
}

func (r *Repository) oldestStatusTime(
	ctx context.Context,
	table string,
	column string,
	condition exp.Expression,
) (time.Time, bool, error) {
	dataset := r.db.Dialect().From(table).Prepared(true).Select(column).Order(goqu.I(column).Asc()).Limit(1)
	if condition != nil {
		dataset = dataset.Where(condition)
	}
	query, args, err := dataset.ToSQL()
	if err != nil {
		return time.Time{}, false, fmt.Errorf("build query: %w", err)
	}
	var value time.Time
	if err = r.db.Get(ctx, &value, query, args...); errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	} else if err != nil {
		return time.Time{}, false, err
	}
	value = value.UTC()
	return value, true, nil
}

func statusProblemCondition(now time.Time) exp.Expression {
	return goqu.Or(
		goqu.I("d.status").Eq(DeliveryStatusFailed),
		goqu.And(
			goqu.I("d.status").Eq(DeliveryStatusProcessing),
			goqu.I("d.lease_until").Lte(now),
		),
		goqu.And(
			goqu.I("d.status").Eq(DeliveryStatusPending),
			goqu.I("d.available_at").Lte(now.Add(-defaultLease)),
		),
	)
}

func statusProblemOrder() []exp.OrderedExpression {
	priority := goqu.Case().
		When(goqu.I("d.status").Eq(DeliveryStatusFailed), statusProblemPriorityFailed).
		When(goqu.I("d.status").Eq(DeliveryStatusProcessing), statusProblemPriorityProcessing).
		Else(statusProblemPriorityPending)
	return []exp.OrderedExpression{priority.Asc(), goqu.I("e.occurred_at").Asc()}
}

func statusProblemGroupOrder() []exp.OrderedExpression {
	priority := goqu.Case().
		When(goqu.I("d.status").Eq(DeliveryStatusFailed), statusProblemPriorityFailed).
		When(goqu.I("d.status").Eq(DeliveryStatusProcessing), statusProblemPriorityProcessing).
		Else(statusProblemPriorityPending)
	return []exp.OrderedExpression{priority.Asc(), goqu.I("oldest_occurred_at").Asc()}
}

func (r *Repository) statusProblemGroups(
	ctx context.Context, now time.Time, limit int,
) ([]StatusProblemGroup, bool, error) {
	dataset := r.db.Dialect().From(goqu.T("outbox_deliveries").As("d")).Prepared(true).
		Join(goqu.T("outbox_events").As("e"), goqu.On(goqu.I("e.id").Eq(goqu.I("d.event_id")))).
		Select(
			goqu.I("d.subscription_id"), goqu.I("e.event_type"), goqu.I("d.status"),
			goqu.COALESCE(goqu.I("d.last_error"), "").As("last_error"),
			goqu.COUNT("*").As("count"), goqu.MAX(goqu.I("d.attempts")).As("max_attempts"),
			goqu.MIN(goqu.I("e.occurred_at")).As("oldest_occurred_at"),
		).
		Where(statusProblemCondition(now)).
		GroupBy(
			goqu.I("d.subscription_id"), goqu.I("e.event_type"), goqu.I("d.status"),
			goqu.I("d.last_error"),
		).
		Order(statusProblemGroupOrder()...).
		Limit(uint(limit + 1))
	query, args, err := dataset.ToSQL()
	if err != nil {
		return nil, false, fmt.Errorf("build query: %w", err)
	}
	var rows []statusProblemGroupRow
	if err = r.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, false, err
	}
	truncated := len(rows) > limit
	if truncated {
		rows = rows[:limit]
	}
	groups := make([]StatusProblemGroup, 0, len(rows))
	for _, row := range rows {
		groups = append(groups, StatusProblemGroup{
			SubscriptionID: row.SubscriptionID, EventType: row.EventType, Status: row.Status,
			LastError: row.LastError, Count: row.Count, MaxAttempts: row.MaxAttempts,
			OldestOccurredAt: time.Unix(0, row.OldestOccurredAtNanos).UTC(),
		})
	}
	return groups, truncated, nil
}

func (r *Repository) statusProblemSamples(
	ctx context.Context, now time.Time, limit int,
) ([]StatusProblemSample, bool, error) {
	dataset := r.db.Dialect().From(goqu.T("outbox_deliveries").As("d")).Prepared(true).
		Join(goqu.T("outbox_events").As("e"), goqu.On(goqu.I("e.id").Eq(goqu.I("d.event_id")))).
		Select(
			goqu.I("d.event_id"), goqu.I("d.subscription_id"), goqu.I("e.event_type"),
			goqu.I("d.status"), goqu.I("d.attempts"),
			goqu.COALESCE(goqu.I("d.last_error"), "").As("last_error"),
			goqu.I("e.occurred_at"), goqu.I("d.updated_at"),
		).
		Where(statusProblemCondition(now)).
		Order(statusProblemOrder()...).
		Limit(uint(limit + 1))
	query, args, err := dataset.ToSQL()
	if err != nil {
		return nil, false, fmt.Errorf("build query: %w", err)
	}
	var rows []statusProblemSampleRow
	if err = r.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, false, err
	}
	truncated := len(rows) > limit
	if truncated {
		rows = rows[:limit]
	}
	samples := make([]StatusProblemSample, 0, len(rows))
	for _, row := range rows {
		samples = append(samples, StatusProblemSample{
			EventID: row.EventID, SubscriptionID: row.SubscriptionID, EventType: row.EventType,
			Status: row.Status, Attempts: row.Attempts, LastError: row.LastError,
			OccurredAt: row.OccurredAt.UTC(), UpdatedAt: row.UpdatedAt.UTC(),
		})
	}
	return samples, truncated, nil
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
