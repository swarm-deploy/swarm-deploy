package network

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

// SQLStore stores the last successfully observed network snapshot.
type SQLStore struct{ db storage.Database }

const maxLookupMatches = 2

type networkPayload struct {
	Scope      string            `json:"scope"`
	Driver     string            `json:"driver"`
	CreatedAt  string            `json:"created_at,omitempty"`
	Internal   bool              `json:"internal"`
	Attachable bool              `json:"attachable"`
	Ingress    bool              `json:"ingress"`
	Managed    bool              `json:"managed"`
	EnableIPv4 bool              `json:"enable_ipv4"`
	EnableIPv6 bool              `json:"enable_ipv6"`
	ConfigOnly bool              `json:"config_only"`
	ConfigFrom string            `json:"config_from,omitempty"`
	IPAMDriver string            `json:"ipam_driver,omitempty"`
	Labels     map[string]string `json:"labels"`
	Options    map[string]string `json:"options"`
	IPAM       []IPAMConfig      `json:"ipam,omitempty"`
	Services   []ServiceEndpoint `json:"services,omitempty"`
	Peers      []Peer            `json:"peers,omitempty"`
}

type networkRow struct {
	ID      string         `db:"id"`
	Name    string         `db:"name"`
	Stack   sql.NullString `db:"stack"`
	Payload []byte         `db:"payload"`
}

// NewSQLStore creates a network repository.
func NewSQLStore(db storage.Database) *SQLStore { return &SQLStore{db: db} }

// ReadAll returns the snapshot in stable name/identifier order.
func (s *SQLStore) ReadAll(ctx context.Context, filter Filter) ([]Info, error) {
	dataset := s.db.Dialect().From("networks").Prepared(true).
		Select("id", "name", "stack", "payload")
	if len(filter.Stacks) > 0 {
		dataset = dataset.Where(goqu.I("stack").In(filter.Stacks))
	}
	query, args, err := dataset.Order(goqu.I("name").Asc(), goqu.I("id").Asc()).ToSQL()
	if err != nil {
		return nil, err
	}
	var rows []networkRow
	if err = s.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	result := make([]Info, 0, len(rows))
	for _, row := range rows {
		item, buildErr := buildInfo(row)
		if buildErr != nil {
			return nil, buildErr
		}
		result = append(result, item)
	}
	return result, nil
}

// Find returns an observed network by exact identifier or unambiguous name.
func (s *SQLStore) Find(ctx context.Context, identifier string) (Info, error) {
	info, err := s.findBy(ctx, goqu.Ex{"id": identifier})
	if err == nil || !errors.Is(err, ErrNotFound) {
		return info, err
	}
	return s.findBy(ctx, goqu.Ex{"name": identifier})
}

func (s *SQLStore) findBy(ctx context.Context, where goqu.Ex) (Info, error) {
	query, args, err := s.db.Dialect().From("networks").Prepared(true).
		Select("id", "name", "stack", "payload").
		Where(where).Limit(maxLookupMatches).ToSQL()
	if err != nil {
		return Info{}, err
	}
	var rows []networkRow
	if err = s.db.Select(ctx, &rows, query, args...); err != nil {
		return Info{}, err
	}
	switch len(rows) {
	case 0:
		return Info{}, ErrNotFound
	case 1:
		return buildInfo(rows[0])
	default:
		return Info{}, ErrAmbiguous
	}
}

// ReplaceSnapshot atomically replaces the complete observed snapshot.
func (s *SQLStore) ReplaceSnapshot(ctx context.Context, networks []Info) error {
	return s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		deleteQuery, _, err := s.db.Dialect().Delete("networks").Prepared(true).ToSQL()
		if err != nil {
			return err
		}
		if _, err = s.db.Exec(ctx, deleteQuery); err != nil {
			return err
		}
		for _, item := range networks {
			payload, marshalErr := marshalPayload(item)
			if marshalErr != nil {
				return marshalErr
			}
			insertQuery, insertArgs, insertErr := s.db.Dialect().Insert("networks").Prepared(true).
				Rows(goqu.Record{
					"id": item.ID, "name": item.Name, "stack": nullableStack(item.Stack), "payload": string(payload),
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

func marshalPayload(info Info) ([]byte, error) {
	payload := networkPayload{
		Scope: info.Scope, Driver: info.Driver, Internal: info.Internal, Attachable: info.Attachable,
		Ingress: info.Ingress, Managed: info.Managed, EnableIPv4: info.EnableIPv4, EnableIPv6: info.EnableIPv6,
		ConfigOnly: info.ConfigOnly, ConfigFrom: info.ConfigFrom, IPAMDriver: info.IPAMDriver,
		Labels: info.Labels, Options: info.Options, IPAM: info.IPAM, Services: info.Services, Peers: info.Peers,
	}
	if !info.CreatedAt.IsZero() {
		payload.CreatedAt = info.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
	}
	data, err := json.Marshal(payload, json.FormatNilMapAsNull(true), json.FormatNilSliceAsNull(true))
	if err != nil {
		return nil, fmt.Errorf("marshal network %q: %w", info.Name, err)
	}
	return data, nil
}

func buildInfo(row networkRow) (Info, error) {
	var payload networkPayload
	if err := json.Unmarshal(row.Payload, &payload); err != nil {
		return Info{}, fmt.Errorf("decode network %q: %w", row.Name, err)
	}
	info := Info{
		ID: row.ID, Name: row.Name, Stack: row.Stack.String, Scope: payload.Scope, Driver: payload.Driver,
		Internal: payload.Internal, Attachable: payload.Attachable, Ingress: payload.Ingress,
		Managed: payload.Managed, EnableIPv4: payload.EnableIPv4, EnableIPv6: payload.EnableIPv6,
		ConfigOnly: payload.ConfigOnly, ConfigFrom: payload.ConfigFrom, IPAMDriver: payload.IPAMDriver,
		Labels: payload.Labels, Options: payload.Options, IPAM: payload.IPAM,
		Services: payload.Services, Peers: payload.Peers,
	}
	if payload.CreatedAt != "" {
		createdAt, err := time.Parse(time.RFC3339Nano, payload.CreatedAt)
		if err != nil {
			return Info{}, fmt.Errorf("decode network %q created_at: %w", row.Name, err)
		}
		info.CreatedAt = createdAt
	}
	return info, nil
}

func nullableStack(stack string) any {
	if stack == "" {
		return nil
	}
	return stack
}
