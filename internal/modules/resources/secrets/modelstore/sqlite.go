package modelstore

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/doug-martin/goqu/v9"
	secretlabels "github.com/swarm-deploy/cloud-secrets/pkg/secret-labels"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/model"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

// SQLStore stores Docker secret metadata, never secret contents.
type SQLStore struct{ db storage.Database }

// secretPayload is the JSON part of a secret_metadata row. It never repeats id, name
// or attributes derived from labels (description, managed, external_path, external_version_id).
type secretPayload struct {
	VersionID uint64            `json:"version_id"`
	Driver    string            `json:"driver,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
}

// secretRow is the raw columns of a secret_metadata row for sqlx scanning.
type secretRow struct {
	ID        string    `db:"id"`
	Name      string    `db:"name"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
	Payload   []byte    `db:"payload"`
}

// NewSQLStore creates a metadata repository.
func NewSQLStore(db storage.Database) *SQLStore { return &SQLStore{db: db} }

func (s *SQLStore) secrets() *goqu.SelectDataset {
	return s.db.Dialect().From("secret_metadata").Prepared(true).
		Select("id", "name", "created_at", "updated_at", "payload")
}

// List returns metadata in stable name/ID order.
func (s *SQLStore) List(ctx context.Context, filter ListFilter) ([]model.Secret, error) {
	dataset := s.secrets()
	if len(filter.IDs) > 0 {
		dataset = dataset.Where(goqu.I("id").In(filter.IDs))
	}
	if len(filter.Names) > 0 {
		dataset = dataset.Where(goqu.I("name").In(filter.Names))
	}
	return s.readSecrets(ctx, dataset.Order(goqu.I("name").Asc(), goqu.I("id").Asc()))
}

func (s *SQLStore) readSecrets(ctx context.Context, dataset *goqu.SelectDataset) ([]model.Secret, error) {
	query, args, err := dataset.ToSQL()
	if err != nil {
		return nil, err
	}
	var rows []secretRow
	if err = s.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	result := make([]model.Secret, 0, len(rows))
	for _, row := range rows {
		secret, buildErr := buildSecret(row)
		if buildErr != nil {
			return nil, buildErr
		}
		result = append(result, secret)
	}
	return result, nil
}

const maxLookupMatches = 2

// Find returns metadata for a single matching secret.
func (s *SQLStore) Find(ctx context.Context, filter FindFilter) (*model.Secret, error) {
	if filter.ID == "" && filter.Name == "" {
		return nil, nil //nolint:nilnil // An absent lookup key cannot identify a secret.
	}
	dataset := s.secrets()
	if filter.ID != "" {
		dataset = dataset.Where(goqu.Ex{"id": filter.ID})
	}
	if filter.Name != "" {
		dataset = dataset.Where(goqu.Ex{"name": filter.Name})
	}
	rows, err := s.readSecrets(ctx, dataset.Limit(maxLookupMatches))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if len(rows) > 1 {
		return nil, errors.New("ambiguous secret filter")
	}
	return &rows[0], nil
}

// Replace atomically replaces the observed snapshot.
func (s *SQLStore) Replace(ctx context.Context, secrets []model.Secret) error {
	return s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		deleteQuery, _, err := s.db.Dialect().Delete("secret_metadata").Prepared(true).ToSQL()
		if err != nil {
			return err
		}
		if _, err = s.db.Exec(ctx, deleteQuery); err != nil {
			return err
		}
		for _, secret := range secrets {
			payload, payloadErr := secretPayloadForStorage(secret)
			if payloadErr != nil {
				return payloadErr
			}
			insertQuery, insertArgs, insertErr := s.db.Dialect().Insert("secret_metadata").Prepared(true).
				Rows(goqu.Record{
					"id": secret.ID, "name": secret.Name, "created_at": secret.CreatedAt.UTC(),
					"updated_at": secret.UpdatedAt.UTC(), "payload": string(payload),
				}).ToSQL()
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

func secretPayloadForStorage(secret model.Secret) ([]byte, error) {
	if secret.CreatedAt.IsZero() || secret.UpdatedAt.IsZero() {
		return nil, fmt.Errorf("secret %q: timestamps are required", secret.Name)
	}
	if err := checkDerivedFields(secret); err != nil {
		return nil, err
	}
	return json.Marshal(secretPayload{
		VersionID: secret.VersionID,
		Driver:    secret.Driver,
		Labels:    secret.Labels,
	})
}

// checkDerivedFields rejects secrets whose label-derived fields disagree with Labels,
// because only Labels are persisted and such values would be silently lost.
func checkDerivedFields(secret model.Secret) error {
	// The collector reports invalid optional metadata at ingestion.
	meta, _ := secretlabels.Parse(secret.Labels)
	derived := map[string][2]string{
		secretlabels.DescriptionLabel:       {secret.Description, meta.Description},
		secretlabels.LogicalPathLabel:       {secret.LogicalPath, meta.LogicalPath},
		secretlabels.ExternalPathLabel:      {secret.ExternalPath, meta.ExternalPath},
		secretlabels.ExternalVersionIDLabel: {secret.ExternalVersionID, meta.ExternalVersionID},
	}
	for field, values := range derived {
		if values[0] != values[1] {
			return fmt.Errorf("secret %q: %s %q is not backed by labels", secret.Name, field, values[0])
		}
	}
	if secret.Managed != meta.Managed {
		return fmt.Errorf("secret %q: managed=%t is not backed by labels", secret.Name, secret.Managed)
	}
	return nil
}

func buildSecret(row secretRow) (model.Secret, error) {
	var payload secretPayload
	if err := json.Unmarshal(row.Payload, &payload); err != nil {
		return model.Secret{}, err
	}
	secret := model.Secret{
		ID:        row.ID,
		Name:      row.Name,
		VersionID: payload.VersionID,
		CreatedAt: row.CreatedAt.UTC(),
		UpdatedAt: row.UpdatedAt.UTC(),
		Driver:    payload.Driver,
		Labels:    payload.Labels,
	}
	// Keep older snapshots readable even if an optional label is malformed.
	_ = secret.ReadLabels()
	return secret, nil
}
