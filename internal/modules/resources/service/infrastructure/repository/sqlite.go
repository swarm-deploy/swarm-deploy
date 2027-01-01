package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

const gitopsOwner = "gitops"

// SQLStore persists service metadata by an unambiguous stack/name key.
type SQLStore struct{ db storage.Database }

// serviceRow is the raw columns of a services row for sqlx scanning.
type serviceRow struct {
	Stack     string         `db:"stack"`
	Name      string         `db:"name"`
	DockerID  string         `db:"docker_id"`
	Payload   []byte         `db:"payload"`
	ManagedBy sql.NullString `db:"managed_by"`
}

// NewSQLStore creates a service repository.
func NewSQLStore(db storage.Database) *SQLStore { return &SQLStore{db: db} }

func (s *SQLStore) services(filter domain.Filter) *goqu.SelectDataset {
	dataset := s.db.Dialect().From("services").Prepared(true)
	if len(filter.Stacks) > 0 {
		dataset = dataset.Where(goqu.I("stack").In(filter.Stacks))
	}
	if filter.Name != "" {
		dataset = dataset.Where(goqu.Ex{"name": filter.Name})
	}
	if filter.DockerID != "" {
		dataset = dataset.Where(goqu.Ex{"docker_id": filter.DockerID})
	}
	if filter.Type != "" {
		dataset = dataset.Where(goqu.Func("json_extract", goqu.I("payload"), "$.type").Eq(filter.Type))
	}
	return dataset
}

// List returns matching services in stack and name order.
func (s *SQLStore) List(ctx context.Context, filter domain.Filter) ([]domain.Info, error) {
	return s.readServices(ctx, s.services(filter).Order(goqu.I("stack").Asc(), goqu.I("name").Asc()))
}

func (s *SQLStore) readServices(ctx context.Context, dataset *goqu.SelectDataset) ([]domain.Info, error) {
	query, args, err := dataset.Select("stack", "name", "docker_id", "payload", "managed_by").ToSQL()
	if err != nil {
		return nil, err
	}
	var rows []serviceRow
	if err = s.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	result := make([]domain.Info, 0, len(rows))
	for _, raw := range rows {
		var row storeInfo
		if err = json.Unmarshal(raw.Payload, &row); err != nil {
			return nil, err
		}
		result = append(result, row.toInfo(raw))
	}
	return result, nil
}

// Exists checks for a match without decoding service metadata.
func (s *SQLStore) Exists(ctx context.Context, filter domain.Filter) (bool, error) {
	query, args, err := s.services(filter).Select(goqu.V(1)).Limit(1).ToSQL()
	if err != nil {
		return false, err
	}
	var found int
	if err = s.db.Get(ctx, &found, query, args...); errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

const maxLookupMatches = 2

// Find reads at most two rows so an ambiguous name cannot select an arbitrary stack.
func (s *SQLStore) Find(ctx context.Context, filter domain.Filter) (*domain.Info, error) {
	dataset := s.services(filter)
	if dataset.GetClauses().Where() == nil {
		return nil, nil //nolint:nilnil // An absent lookup key cannot identify a service.
	}
	rows, err := s.readServices(ctx, dataset.Limit(maxLookupMatches))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if len(rows) > 1 {
		return nil, errors.New("ambiguous service filter")
	}
	return &rows[0], nil
}

// ReplaceStackOnce applies the managed stack once per source event, reporting catalog changes.
// A new receipt is retained even when the catalog is unchanged.
func (s *SQLStore) ReplaceStackOnce(
	ctx context.Context, sourceEventID string, stack string, services []domain.Info,
) (bool, error) {
	var changed bool
	err := s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		query, args, err := s.db.Dialect().Insert("service_catalog_receipts").Prepared(true).
			Rows(goqu.Record{"source_event_id": sourceEventID}).
			OnConflict(goqu.DoNothing()).ToSQL()
		if err != nil {
			return err
		}
		result, err := s.db.Exec(ctx, query, args...)
		if err != nil {
			return err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if inserted == 0 {
			return nil
		}
		changed, err = s.replaceManagedStack(ctx, stack, services)
		return err
	})
	return changed && err == nil, err
}

// ReplaceStack atomically replaces only the GitOps-owned part of a stack.
func (s *SQLStore) ReplaceStack(ctx context.Context, stack string, services []domain.Info) error {
	return s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		_, err := s.replaceManagedStack(ctx, stack, services)
		return err
	})
}

func (s *SQLStore) replaceManagedStack(ctx context.Context, stack string, services []domain.Info) (bool, error) {
	if err := validateServices(services, true); err != nil {
		return false, err
	}
	names := make([]string, 0, len(services))
	changed := false
	for _, info := range services {
		info.Stack = stack
		names = append(names, info.Name)
		updated, err := s.upsert(ctx, info, true)
		if err != nil {
			return false, err
		}
		changed = changed || updated
	}
	deletion := s.db.Dialect().Delete("services").Prepared(true).
		Where(goqu.Ex{"stack": stack, "managed_by": gitopsOwner})
	if len(names) > 0 {
		deletion = deletion.Where(goqu.I("name").NotIn(names))
	}
	deleted, err := s.executeChange(ctx, deletion)
	return changed || deleted, err
}

// ReplaceUnmanagedSnapshot applies a complete discovery result without touching GitOps-owned rows.
// Ownership conditions are enforced by the writes themselves, inside the transaction.
func (s *SQLStore) ReplaceUnmanagedSnapshot(ctx context.Context, services []domain.Info) (bool, error) {
	changed := false
	err := s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := validateServices(services, false); err != nil {
			return err
		}
		deletion := s.db.Dialect().Delete("services").Prepared(true).Where(goqu.Ex{"managed_by": nil})
		for _, info := range services {
			updated, err := s.upsert(ctx, info, false)
			if err != nil {
				return err
			}
			changed = changed || updated
			deletion = deletion.Where(goqu.Or(goqu.I("stack").Neq(info.Stack), goqu.I("name").Neq(info.Name)))
		}
		deleted, err := s.executeChange(ctx, deletion)
		changed = changed || deleted
		return err
	})
	return changed && err == nil, err
}

func validateServices(services []domain.Info, singleStack bool) error {
	seen := make(map[[2]string]bool, len(services))
	for _, info := range services {
		if info.Name == "" {
			return fmt.Errorf("service name is required")
		}
		key := [2]string{info.Stack, info.Name}
		if singleStack {
			key[0] = ""
		}
		if seen[key] {
			return fmt.Errorf("duplicate service name: %s", info.Name)
		}
		seen[key] = true
	}
	return nil
}

func (s *SQLStore) upsert(ctx context.Context, info domain.Info, managed bool) (bool, error) {
	payload, err := json.Marshal(storeInfoFromServiceInfo(info), json.FormatNilSliceAsNull(true), json.Deterministic(true))
	if err != nil {
		return false, err
	}
	var owner any
	if managed {
		owner = gitopsOwner
	}
	inserted, err := s.executeChange(ctx, s.db.Dialect().Insert("services").Prepared(true).
		Rows(goqu.Record{
			"stack": info.Stack, "name": info.Name, "docker_id": info.DockerID,
			"payload": string(payload), "managed_by": owner,
		}).
		OnConflict(goqu.DoNothing()))
	if err != nil || inserted {
		return inserted, err
	}
	equal, err := s.serviceMatches(ctx, info, payload, managed)
	if err != nil {
		return false, err
	}
	if equal {
		if !managed {
			return false, nil
		}
		return s.executeChange(ctx, s.db.Dialect().Update("services").Prepared(true).
			Set(goqu.Record{"managed_by": owner}).Where(goqu.Ex{"stack": info.Stack, "name": info.Name, "managed_by": nil}))
	}
	update := s.db.Dialect().Update("services").Prepared(true).
		Set(goqu.Record{"docker_id": info.DockerID, "payload": string(payload), "managed_by": owner}).
		Where(goqu.Ex{"stack": info.Stack, "name": info.Name})
	changed := goqu.Or(goqu.I("docker_id").Neq(info.DockerID), goqu.I("payload").Neq(string(payload)))
	if managed {
		update = update.Where(goqu.Or(changed, goqu.I("managed_by").IsNull()))
	} else {
		update = update.Where(goqu.I("managed_by").IsNull(), changed)
	}
	return s.executeChange(ctx, update)
}

// serviceMatches ignores legacy JSON formatting/key order and skips protected GitOps rows.
// The subsequent write still enforces ownership in SQL; this read is only for change detection.
func (s *SQLStore) serviceMatches(ctx context.Context, info domain.Info, payload []byte, managed bool) (bool, error) {
	query := s.db.Dialect().From("services").Prepared(true).Select("docker_id", "payload").
		Where(goqu.Ex{"stack": info.Stack, "name": info.Name})
	if !managed {
		query = query.Where(goqu.Ex{"managed_by": nil})
	}
	sqlQuery, args, err := query.ToSQL()
	if err != nil {
		return false, err
	}
	var raw serviceRow
	if err = s.db.Get(ctx, &raw, sqlQuery, args...); errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if raw.DockerID != info.DockerID {
		return false, nil
	}
	var existing storeInfo
	if err = json.Unmarshal(raw.Payload, &existing); err != nil {
		return false, err
	}
	normalized, err := json.Marshal(existing, json.FormatNilSliceAsNull(true), json.Deterministic(true))
	return bytes.Equal(normalized, payload), err
}

func (s *SQLStore) executeChange(ctx context.Context, query interface{ ToSQL() (string, []any, error) }) (bool, error) {
	sqlQuery, args, err := query.ToSQL()
	if err != nil {
		return false, err
	}
	result, err := s.db.Exec(ctx, sqlQuery, args...)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}
