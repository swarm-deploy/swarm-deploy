package repository

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"modernc.org/sqlite"
	sqlitecode "modernc.org/sqlite/lib"
)

var alertColumns = []any{
	"id", "fingerprint", "kind", "resource_type", "resource_id", "deployment_id", "status",
	"opened_at", "updated_at", "resolved_at", "payload",
}

// SQLStore persists alert lifecycle independently of the delivery queue.
type SQLStore struct{ db storage.Database }

// NewSQLStore creates an alert repository.
func NewSQLStore(db storage.Database) *SQLStore { return &SQLStore{db: db} }

// Create inserts an incident with database-enforced open-fingerprint uniqueness.
func (s *SQLStore) Create(ctx context.Context, alert domain.Alert) error {
	return s.write(ctx, alert, false)
}

// Update replaces an existing incident.
func (s *SQLStore) Update(ctx context.Context, alert domain.Alert) error {
	return s.write(ctx, alert, true)
}

func (s *SQLStore) write(ctx context.Context, alert domain.Alert, update bool) error {
	payload, err := json.Marshal(payloadFromAlert(alert))
	if err != nil {
		return err
	}
	resolved, err := alertResolvedAt(alert)
	if err != nil {
		return err
	}
	deploymentID := sql.NullString{}
	if alert.DeploymentID != "" {
		deploymentID = sql.NullString{String: alert.DeploymentID, Valid: true}
	}
	return s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		query, args, buildErr := s.alertWriteStatement(alert, deploymentID, resolved, string(payload), update)
		if buildErr != nil {
			return buildErr
		}
		result, writeErr := s.db.Exec(ctx, query, args...)
		if writeErr != nil {
			var constraint *sqlite.Error
			if errors.As(writeErr, &constraint) && constraint.Code() == sqlitecode.SQLITE_CONSTRAINT_UNIQUE {
				return domain.ErrOpenAlertExists
			}
			return writeErr
		}
		count, countErr := result.RowsAffected()
		if countErr != nil {
			return countErr
		}
		if count != 1 {
			return s.alertWriteMiss(ctx, alert.ID, update)
		}
		if alert.Status != domain.AlertStatusResolved {
			return nil
		}
		retained := s.db.Dialect().From("alerts").Prepared(true).
			Select("id").
			Where(goqu.Ex{"status": domain.AlertStatusResolved}).
			Order(goqu.I("resolved_at").Desc(), goqu.I("id").Desc()).
			Limit(domain.MaxStoredResolvedAlerts)
		query, args, buildErr = s.db.Dialect().Delete("alerts").Prepared(true).
			Where(goqu.Ex{"status": domain.AlertStatusResolved}, goqu.C("id").NotIn(retained)).
			ToSQL()
		if buildErr != nil {
			return buildErr
		}
		_, writeErr = s.db.Exec(ctx, query, args...)
		return writeErr
	})
}

func alertResolvedAt(alert domain.Alert) (sql.NullTime, error) {
	if alert.OpenedAt.IsZero() || alert.UpdatedAt.IsZero() {
		return sql.NullTime{}, fmt.Errorf("alert timestamps are required")
	}
	if alert.ResolvedAt == nil {
		return sql.NullTime{}, nil
	}
	if alert.ResolvedAt.IsZero() {
		return sql.NullTime{}, fmt.Errorf("resolved alert timestamp is required")
	}
	return sql.NullTime{Time: alert.ResolvedAt.UTC(), Valid: true}, nil
}

func (s *SQLStore) alertWriteStatement(
	alert domain.Alert, deploymentID sql.NullString, resolved sql.NullTime, payload string, update bool,
) (string, []any, error) {
	if update {
		record := goqu.Record{
			"fingerprint": alert.Fingerprint, "kind": alert.Kind, "resource_type": alert.ResourceType,
			"resource_id": alert.ResourceID, "deployment_id": deploymentID, "status": alert.Status,
			"updated_at": alert.UpdatedAt.UTC(), "resolved_at": resolved, "payload": payload,
		}
		return s.db.Dialect().Update("alerts").Prepared(true).Set(record).
			Where(goqu.Ex{"id": alert.ID, "opened_at": alert.OpenedAt.UTC()}).ToSQL()
	}
	record := goqu.Record{
		"id": alert.ID, "fingerprint": alert.Fingerprint, "kind": alert.Kind, "resource_type": alert.ResourceType,
		"resource_id": alert.ResourceID, "deployment_id": deploymentID, "status": alert.Status,
		"opened_at": alert.OpenedAt.UTC(), "updated_at": alert.UpdatedAt.UTC(),
		"resolved_at": resolved, "payload": payload,
	}
	return s.db.Dialect().Insert("alerts").Prepared(true).Rows(record).ToSQL()
}

func (s *SQLStore) alertWriteMiss(ctx context.Context, id string, update bool) error {
	if !update {
		return domain.ErrAlertNotFound
	}
	var openedAt time.Time
	query, args, err := s.db.Dialect().From("alerts").Prepared(true).
		Select("opened_at").Where(goqu.Ex{"id": id}).ToSQL()
	if err != nil {
		return err
	}
	err = s.db.Get(ctx, &openedAt, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrAlertNotFound
	}
	if err != nil {
		return err
	}
	return domain.ErrAlertOpenedAtChanged
}

const maxLookupMatches = 2

// Find reads at most two matching incidents, independently of list pagination.
func (s *SQLStore) Find(ctx context.Context, filter domain.FindFilter) (*domain.Alert, error) {
	if filter.ID == "" && filter.Fingerprint == "" {
		return nil, nil //nolint:nilnil // An absent lookup key cannot identify an incident.
	}
	dataset := s.alerts(filter.Status)
	if filter.ID != "" {
		dataset = dataset.Where(goqu.Ex{"id": filter.ID})
	}
	if filter.Fingerprint != "" {
		dataset = dataset.Where(goqu.Ex{"fingerprint": filter.Fingerprint})
	}
	rows, err := s.readAlerts(ctx, dataset.Limit(maxLookupMatches))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if len(rows) > 1 {
		return nil, errors.New("ambiguous alert filter")
	}
	return &rows[0], nil
}

func (s *SQLStore) alerts(status domain.AlertStatus) *goqu.SelectDataset {
	dataset := s.db.Dialect().From("alerts").Prepared(true).Select(alertColumns...)
	if status != "" {
		dataset = dataset.Where(goqu.Ex{"status": status})
	}
	return dataset
}

// List returns matching alerts, newest first with a stable ID tie-breaker.
func (s *SQLStore) List(ctx context.Context, filter domain.ListFilter) ([]domain.Alert, error) {
	dataset := s.alerts(filter.Status)
	if filter.ServiceName != "" {
		// Resource IDs are either "service" or "stack/service". Match literal names before applying the limit.
		id := goqu.I("resource_id")
		dataset = dataset.Where(goqu.Ex{"resource_type": domain.ResourceTypeService},
			goqu.Or(id.Eq(filter.ServiceName),
				goqu.Func("substr", id, goqu.L("instr(resource_id, '/') + 1")).Eq(filter.ServiceName)))
	}
	if filter.Kind != "" {
		dataset = dataset.Where(goqu.Ex{"kind": filter.Kind})
	}
	if filter.ResourceType != "" {
		dataset = dataset.Where(goqu.Ex{"resource_type": filter.ResourceType})
	}
	if filter.ResourceID != "" {
		dataset = dataset.Where(goqu.Ex{"resource_id": filter.ResourceID})
	}
	if filter.DeploymentID != "" {
		dataset = dataset.Where(goqu.Ex{"deployment_id": filter.DeploymentID})
	}
	order := goqu.I("updated_at")
	if filter.OrderByOpenedAt {
		order = goqu.I("opened_at")
	}
	dataset = dataset.Order(order.Desc(), goqu.I("id").Asc())
	if filter.Limit > 0 {
		dataset = dataset.Limit(uint(filter.Limit))
	}
	return s.readAlerts(ctx, dataset)
}

func (s *SQLStore) readAlerts(ctx context.Context, dataset *goqu.SelectDataset) ([]domain.Alert, error) {
	query, args, err := dataset.ToSQL()
	if err != nil {
		return nil, err
	}
	var rows []alertRow
	if err = s.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	alerts := make([]domain.Alert, 0, len(rows))
	for _, row := range rows {
		alert, convertErr := row.toAlert()
		if convertErr != nil {
			return nil, convertErr
		}
		alerts = append(alerts, alert)
	}
	return alerts, nil
}

// IncrementFailureStreak records another consecutive failure and returns the new count.
func (s *SQLStore) IncrementFailureStreak(ctx context.Context, fingerprint string) (uint64, error) {
	var failures uint64
	err := s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		// goqu's SQLite dialect disables RETURNING, which the SQLite driver supports.
		query, args, buildErr := goqu.Insert("alert_failure_streaks").Prepared(true).
			Rows(goqu.Record{"fingerprint": fingerprint, "failures": 1}).
			OnConflict(goqu.DoUpdate("fingerprint", goqu.Record{"failures": goqu.L("? + ?", goqu.C("failures"), 1)})).
			Returning("failures").ToSQL()
		if buildErr != nil {
			return buildErr
		}
		return s.db.Get(ctx, &failures, query, args...)
	})
	return failures, err
}

// ResetFailureStreak clears consecutive failures after recovery.
func (s *SQLStore) ResetFailureStreak(ctx context.Context, fingerprint string) error {
	query, args, err := s.db.Dialect().Delete("alert_failure_streaks").Prepared(true).
		Where(goqu.Ex{"fingerprint": fingerprint}).ToSQL()
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, query, args...)
	return err
}

// ResetFailureStreaksExcept clears stack counters for resources absent from the desired configuration.
func (s *SQLStore) ResetFailureStreaksExcept(ctx context.Context, fingerprints []string) error {
	dataset := s.db.Dialect().Delete("alert_failure_streaks").Prepared(true).
		Where(goqu.C("fingerprint").Like(string(domain.AlertKindSyncFailed) + ":" +
			string(domain.ResourceTypeStack) + ":%"))
	if len(fingerprints) > 0 {
		dataset = dataset.Where(goqu.I("fingerprint").NotIn(fingerprints))
	}
	query, args, err := dataset.ToSQL()
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, query, args...)
	return err
}

// ConsumeLatest ignores delayed events older than the last applied resource transition.
func (s *SQLStore) ConsumeLatest(
	ctx context.Context, id, resource string, at time.Time, apply func(context.Context) error,
) error {
	if id == "" || at.IsZero() {
		return fmt.Errorf("alert projection requires source event ID and timestamp")
	}
	return s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		accepted, err := storage.AdvanceProjection(ctx, s.db, "alerts", resource, at, id)
		if err != nil {
			return err
		}
		if !accepted {
			return nil
		}
		return apply(ctx)
	})
}
