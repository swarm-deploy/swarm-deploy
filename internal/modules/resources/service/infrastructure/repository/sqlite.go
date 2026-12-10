package repository

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

// SQLStore persists service metadata by an unambiguous stack/name key.
type SQLStore struct{ db storage.Database }

// serviceRow is the raw columns of a services row for sqlx scanning.
type serviceRow struct {
	Stack   string `db:"stack"`
	Name    string `db:"name"`
	Payload []byte `db:"payload"`
}

// NewSQLStore creates a service repository.
func NewSQLStore(db storage.Database) *SQLStore { return &SQLStore{db: db} }

// ReadAll returns the service catalog in stack/name order.
func (s *SQLStore) ReadAll(ctx context.Context) ([]domain.Info, error) {
	return s.readServices(ctx, s.db.Dialect().From("services").
		Order(goqu.I("stack").Asc(), goqu.I("name").Asc()))
}

// ReadByStack returns only exact stack matches in service-name order.
func (s *SQLStore) ReadByStack(ctx context.Context, stack string) ([]domain.Info, error) {
	return s.readServices(ctx, s.db.Dialect().From("services").
		Where(goqu.Ex{"stack": stack}).Order(goqu.I("name").Asc()))
}

func (s *SQLStore) readServices(ctx context.Context, dataset *goqu.SelectDataset) ([]domain.Info, error) {
	query, args, err := dataset.Prepared(true).Select("stack", "name", "payload").ToSQL()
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
		result = append(result, row.toInfo(raw.Stack, raw.Name))
	}
	return result, nil
}

// StackExists checks identity without loading or decoding service payloads.
func (s *SQLStore) StackExists(ctx context.Context, stack string) (bool, error) {
	if stack == "" {
		return false, nil
	}
	query, args, err := s.db.Dialect().From("services").Prepared(true).
		Select(goqu.V(1)).Where(goqu.Ex{"stack": stack}).Limit(1).ToSQL()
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

// Get returns one catalog entry without hiding SQL errors.
func (s *SQLStore) Find(ctx context.Context, stack, name string) (domain.Info, bool, error) {
	query, args, err := s.db.Dialect().From("services").Prepared(true).
		Select("payload").Where(goqu.Ex{"stack": stack, "name": name}).ToSQL()
	if err != nil {
		return domain.Info{}, false, err
	}
	var payload []byte
	err = s.db.Get(ctx, &payload, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Info{}, false, nil
	}
	if err != nil {
		return domain.Info{}, false, err
	}
	var row storeInfo
	if err = json.Unmarshal(payload, &row); err != nil {
		return domain.Info{}, false, err
	}
	return row.toInfo(stack, name), true, nil
}

// ReplaceStackOnce replaces one stack's catalog for a source event at most once.
func (s *SQLStore) ReplaceStackOnce(
	ctx context.Context, sourceEventID string, stack string, services []domain.Info,
) (bool, error) {
	var accepted bool
	err := s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		query, args, err := s.db.Dialect().Insert("service_catalog_receipts").Prepared(true).
			Rows(goqu.Record{"source_event_id": sourceEventID}).
			OnConflict(goqu.DoNothing()).
			ToSQL()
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
		if err = s.ReplaceStack(ctx, stack, services); err != nil {
			return fmt.Errorf("persist services for stack %s: %w", stack, err)
		}
		accepted = true
		return nil
	})
	return accepted, err
}

// ReplaceStack atomically replaces one stack's service metadata.
func (s *SQLStore) ReplaceStack(ctx context.Context, stack string, services []domain.Info) error {
	return s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		deleteQuery, deleteArgs, err := s.db.Dialect().Delete("services").Prepared(true).
			Where(goqu.Ex{"stack": stack}).ToSQL()
		if err != nil {
			return err
		}
		if _, err = s.db.Exec(ctx, deleteQuery, deleteArgs...); err != nil {
			return err
		}
		for _, info := range services {
			if info.Name == "" {
				return fmt.Errorf("service name is required")
			}
			payload, marshalErr := json.Marshal(storeInfoFromServiceInfo(info), json.FormatNilSliceAsNull(true))
			if marshalErr != nil {
				return marshalErr
			}
			insertQuery, insertArgs, insertErr := s.db.Dialect().Insert("services").Prepared(true).
				Rows(goqu.Record{"stack": stack, "name": info.Name, "payload": string(payload)}).ToSQL()
			if insertErr != nil {
				return insertErr
			}
			if _, err = s.db.Exec(ctx, insertQuery, insertArgs...); err != nil {
				return err
			}
		}
		return nil
	})
}
