// Package repository persists Release Management models in SQLite.
package repository

import (
	"context"
	"database/sql"
	"encoding/base64"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"errors"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
	releasemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

const (
	defaultLimit = 20
	maxLimit     = 100
)

var releaseColumns = []any{
	"id", "stack_name", "service_name", "source", "external_id", "revision", "author", "body", "created_at", "updated_at",
}

// ErrNotFound means the requested release does not exist.
var ErrNotFound = errors.New("release not found")

// ErrInvalidCursor means a release list cursor is malformed or unsupported.
var ErrInvalidCursor = errors.New("invalid release cursor")

// SQLStore owns Release Management persistence and read queries.
type SQLStore struct{ db storage.Database }

// NewSQLStore creates a Release Management repository on the application database.
func NewSQLStore(db storage.Database) *SQLStore { return &SQLStore{db: db} }

// Project idempotently upserts one release and links it to a Deployment.
func (s *SQLStore) Project(ctx context.Context, projection releasemodel.Projection) (releasemodel.Release, error) {
	var release releasemodel.Release
	err := s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		candidate := projection.Release
		candidate.ID = uuid.NewString()
		candidate.CreatedAt = projection.ObservedAt.UTC()
		candidate.UpdatedAt = projection.ObservedAt.UTC()
		query, args, err := s.db.Dialect().Insert("releases").Prepared(true).Rows(goqu.Record{
			"id": candidate.ID, "stack_name": candidate.StackName, "service_name": candidate.ServiceName,
			"source": candidate.Source, "external_id": candidate.ExternalID, "author": candidate.Author,
			"revision": candidate.Revision,
			"body":     candidate.Body, "created_at": candidate.CreatedAt, "updated_at": candidate.UpdatedAt,
		}).OnConflict(goqu.DoNothing()).ToSQL()
		if err != nil {
			return err
		}
		if _, err = s.db.Exec(ctx, query, args...); err != nil {
			return err
		}

		identity := goqu.Ex{
			"stack_name": candidate.StackName, "service_name": candidate.ServiceName,
			"source": candidate.Source, "external_id": candidate.ExternalID,
		}
		query, args, err = s.db.Dialect().Update("releases").Prepared(true).Set(goqu.Record{
			"revision": candidate.Revision,
			"author":   candidate.Author, "body": candidate.Body, "updated_at": candidate.UpdatedAt,
		}).Where(identity, goqu.C("updated_at").Lte(candidate.UpdatedAt)).ToSQL()
		if err != nil {
			return err
		}
		if _, err = s.db.Exec(ctx, query, args...); err != nil {
			return err
		}

		release, err = s.getByIdentity(ctx, identity)
		if err != nil {
			return err
		}
		query, args, err = s.db.Dialect().Insert("release_deployments").Prepared(true).Rows(goqu.Record{
			"release_id": release.ID, "deployment_id": projection.DeploymentID,
			"linked_at": projection.ObservedAt.UTC(),
		}).OnConflict(goqu.DoNothing()).ToSQL()
		if err != nil {
			return err
		}
		_, err = s.db.Exec(ctx, query, args...)
		return err
	})
	return release, err
}

func (s *SQLStore) getByIdentity(ctx context.Context, identity goqu.Ex) (releasemodel.Release, error) {
	query, args, err := s.db.Dialect().From("releases").Prepared(true).
		Select(releaseColumns...).Where(identity).ToSQL()
	if err != nil {
		return releasemodel.Release{}, err
	}
	var release releasemodel.Release
	err = s.db.Get(ctx, &release, query, args...)
	return release, notFound(err)
}

// Get returns one release by internal ID.
func (s *SQLStore) Get(ctx context.Context, id string) (releasemodel.Release, error) {
	query, args, err := s.db.Dialect().From("releases").Prepared(true).
		Select(releaseColumns...).Where(goqu.Ex{"id": id}).ToSQL()
	if err != nil {
		return releasemodel.Release{}, err
	}
	var release releasemodel.Release
	err = s.db.Get(ctx, &release, query, args...)
	return release, notFound(err)
}

// List returns a stable newest-first release page.
func (s *SQLStore) List(ctx context.Context, filter releasemodel.ListFilter) (releasemodel.Page, error) {
	dataset := s.db.Dialect().From("releases").Prepared(true).Select(releaseColumns...)
	if filter.StackName != "" {
		dataset = dataset.Where(goqu.Ex{"stack_name": filter.StackName})
	}
	if filter.ServiceName != "" {
		dataset = dataset.Where(goqu.Ex{"service_name": filter.ServiceName})
	}
	if filter.DeploymentID != "" {
		dataset = dataset.Where(goqu.L(`EXISTS (SELECT 1 FROM release_deployments AS linked
			WHERE linked.release_id = releases.id AND linked.deployment_id = ?)`, filter.DeploymentID))
	}
	if filter.Cursor != "" {
		createdAt, id, err := decodeCursor(filter.Cursor)
		if err != nil {
			return releasemodel.Page{}, err
		}
		dataset = dataset.Where(goqu.Or(
			goqu.C("created_at").Lt(createdAt),
			goqu.And(goqu.C("created_at").Eq(createdAt), goqu.C("id").Lt(id)),
		))
	}
	limit := filter.Limit
	if limit < 1 || limit > maxLimit {
		limit = defaultLimit
	}
	dataset = dataset.Order(goqu.I("created_at").Desc(), goqu.I("id").Desc()).Limit(uint(limit + 1))
	query, args, err := dataset.ToSQL()
	if err != nil {
		return releasemodel.Page{}, err
	}
	items := make([]releasemodel.Release, 0)
	if err = s.db.Select(ctx, &items, query, args...); err != nil {
		return releasemodel.Page{}, err
	}
	page := releasemodel.Page{Releases: items}
	if len(items) > limit {
		last := items[limit-1]
		page.NextCursor = encodeCursor(last.CreatedAt, last.ID)
		page.Releases = items[:limit]
	}
	return page, nil
}

// ByDeployment returns all releases linked to one Deployment.
func (s *SQLStore) ByDeployment(ctx context.Context, deploymentID string) ([]releasemodel.Release, error) {
	query, args, err := s.db.Dialect().From(goqu.T("releases").As("release")).Prepared(true).
		Join(goqu.T("release_deployments").As("linked"),
			goqu.On(goqu.I("linked.release_id").Eq(goqu.I("release.id")))).
		Select(
			goqu.I("release.id").As("id"), goqu.I("release.stack_name").As("stack_name"),
			goqu.I("release.service_name").As("service_name"), goqu.I("release.source").As("source"),
			goqu.I("release.revision").As("revision"),
			goqu.I("release.external_id").As("external_id"), goqu.I("release.author").As("author"),
			goqu.I("release.body").As("body"), goqu.I("release.created_at").As("created_at"),
			goqu.I("release.updated_at").As("updated_at"),
		).
		Where(goqu.Ex{"linked.deployment_id": deploymentID}).
		Order(goqu.I("release.created_at").Desc(), goqu.I("release.id").Desc()).ToSQL()
	if err != nil {
		return nil, err
	}
	items := make([]releasemodel.Release, 0)
	err = s.db.Select(ctx, &items, query, args...)
	return items, err
}

// DeploymentIDs returns logical Deployment references linked to a release.
// A positive limit returns the newest links first; a non-positive limit returns the full history oldest first.
func (s *SQLStore) DeploymentIDs(ctx context.Context, releaseID string, limit int) ([]string, error) {
	dataset := s.db.Dialect().From("release_deployments").Prepared(true).
		Select("deployment_id").Where(goqu.Ex{"release_id": releaseID})
	if limit > 0 {
		dataset = dataset.Order(goqu.I("linked_at").Desc(), goqu.I("deployment_id").Desc()).Limit(uint(limit))
	} else {
		dataset = dataset.Order(goqu.I("linked_at").Asc(), goqu.I("deployment_id").Asc())
	}
	query, args, err := dataset.ToSQL()
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0)
	err = s.db.Select(ctx, &ids, query, args...)
	return ids, err
}

type cursor struct {
	CreatedAt int64  `json:"created_at"`
	ID        string `json:"id"`
}

func encodeCursor(createdAt time.Time, id string) string {
	payload, _ := json.Marshal(cursor{CreatedAt: createdAt.UnixNano(), ID: id}, jsonv1.DefaultOptionsV1())
	return base64.RawURLEncoding.EncodeToString(payload)
}

func decodeCursor(encoded string) (time.Time, string, error) {
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return time.Time{}, "", ErrInvalidCursor
	}
	var value cursor
	err = json.Unmarshal(payload, &value, jsonv1.DefaultOptionsV1())
	if err != nil || value.ID == "" || value.CreatedAt == 0 {
		return time.Time{}, "", ErrInvalidCursor
	}
	return time.Unix(0, value.CreatedAt).UTC(), value.ID, nil
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
