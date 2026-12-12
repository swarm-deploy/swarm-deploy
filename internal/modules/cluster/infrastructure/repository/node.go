package repository

import (
	"context"
	"encoding/json/v2"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

// NodeRepository stores the last observed node snapshot.
type NodeRepository struct{ db storage.Database }

var _ domain.NodeRepository = (*NodeRepository)(nil)

// NewNodeRepository creates a node repository.
func NewNodeRepository(db storage.Database) *NodeRepository { return &NodeRepository{db: db} }

// ReadAll returns the snapshot in hostname/ID order.
func (s *NodeRepository) ReadAll(ctx context.Context) ([]domain.Node, error) {
	// Reassemble the domain document from the stored payload and indexed columns.
	// JSON null was also readable as an empty payload by the previous store.
	payload := goqu.Case().When(goqu.Func("json_type", goqu.I("payload")).Eq("null"), "{}").Else(goqu.I("payload"))
	query, args, err := s.db.Dialect().From("nodes").Prepared(true).
		Select(goqu.Func("json_set", payload, "$.id", goqu.I("id"), "$.hostname", goqu.I("hostname"))).
		Order(goqu.I("hostname").Asc(), goqu.I("id").Asc()).ToSQL()
	if err != nil {
		return nil, err
	}
	var rows []string
	if err = s.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	result := make([]domain.Node, 0, len(rows))
	for _, row := range rows {
		var node domain.Node
		if err = json.Unmarshal([]byte(row), &node); err != nil {
			return nil, err
		}
		result = append(result, node)
	}
	return result, nil
}

// ReadByID returns one node from the last observed snapshot.
func (s *NodeRepository) ReadByID(ctx context.Context, id string) (domain.Node, bool, error) {
	payload := goqu.Case().When(goqu.Func("json_type", goqu.I("payload")).Eq("null"), "{}").Else(goqu.I("payload"))
	query, args, err := s.db.Dialect().From("nodes").Prepared(true).
		Select(goqu.Func("json_set", payload, "$.id", goqu.I("id"), "$.hostname", goqu.I("hostname"))).
		Where(goqu.I("id").Eq(id)).Limit(1).ToSQL()
	if err != nil {
		return domain.Node{}, false, err
	}
	var rows []string
	if err = s.db.Select(ctx, &rows, query, args...); err != nil {
		return domain.Node{}, false, err
	}
	if len(rows) == 0 {
		return domain.Node{}, false, nil
	}
	var node domain.Node
	if err = json.Unmarshal([]byte(rows[0]), &node); err != nil {
		return domain.Node{}, false, err
	}
	return node, true, nil
}

// Lookup returns an independent node lookup.
func (s *NodeRepository) Lookup(ctx context.Context) (map[string]domain.Node, error) {
	nodes, err := s.ReadAll(ctx)
	if err != nil {
		return nil, err
	}
	result := make(map[string]domain.Node, len(nodes))
	for _, node := range nodes {
		result[node.ID] = node
	}
	return result, nil
}

// ReplaceSnapshot atomically replaces the observed snapshot.
func (s *NodeRepository) ReplaceSnapshot(ctx context.Context, nodes []domain.Node) error {
	return s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		deleteQuery, _, err := s.db.Dialect().Delete("nodes").Prepared(true).ToSQL()
		if err != nil {
			return err
		}
		if _, err = s.db.Exec(ctx, deleteQuery); err != nil {
			return err
		}
		for _, node := range nodes {
			if _, err = s.ObserveIdentity(ctx, node.ID); err != nil {
				return err
			}
			payload, marshalErr := json.Marshal(node, json.FormatNilMapAsNull(true))
			if marshalErr != nil {
				return marshalErr
			}
			// Keep id and hostname exclusively in their indexed columns, as before.
			insertQuery, insertArgs, insertErr := s.db.Dialect().Insert("nodes").Prepared(true).
				Rows(goqu.Record{
					"id": node.ID, "hostname": node.Hostname,
					"payload": goqu.Func("json_remove", string(payload), "$.id", "$.hostname"),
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

// ObserveIdentity remembers IDs across snapshot disappearance and process restarts.
// It returns true only on the first observation, and joins the snapshot transaction.
func (s *NodeRepository) ObserveIdentity(ctx context.Context, id string) (bool, error) {
	query, args, err := s.db.Dialect().Insert("node_identities").Prepared(true).
		Rows(goqu.Record{"id": id}).OnConflict(goqu.DoNothing()).ToSQL()
	if err != nil {
		return false, err
	}
	result, err := s.db.Exec(ctx, query, args...)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}
