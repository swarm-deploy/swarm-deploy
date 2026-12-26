package deletion

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

type repository struct{ db storage.Database }

const table = "gitops_stack_deletions"

type row struct {
	ID        string     `db:"id"`
	Stack     string     `db:"stack"`
	Instance  string     `db:"stack_id"`
	Source    string     `db:"source"`
	Status    string     `db:"status"`
	Revision  string     `db:"revision"`
	Created   time.Time  `db:"created_at"`
	Confirmed *time.Time `db:"confirmed_at"`
	Actor     string     `db:"confirmed_by"`
	Payload   string     `db:"plan_payload"`
	Error     string     `db:"last_error"`
}

type approval struct {
	Started bool
	Targets []Resource
}

func (d row) approval() (approval, error) {
	var a approval
	err := json.Unmarshal([]byte(d.Payload), &a)
	return a, err
}

func (r repository) list(ctx context.Context) ([]row, error) {
	q, args, err := r.db.Dialect().From(table).Prepared(true).Order(goqu.I("stack").Asc()).ToSQL()
	if err != nil {
		return nil, err
	}
	var rows []row
	err = r.db.Select(ctx, &rows, q, args...)
	return rows, err
}

func (r repository) get(ctx context.Context, id string) (row, error) {
	q, args, err := r.db.Dialect().From(table).Prepared(true).Where(goqu.Ex{"id": id}).ToSQL()
	if err != nil {
		return row{}, err
	}
	var d row
	err = r.db.Get(ctx, &d, q, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return row{}, ErrConflict
	}
	return d, err
}

func (r repository) insert(ctx context.Context, d row) error {
	q, args, err := r.db.Dialect().Insert(table).Prepared(true).Rows(d).ToSQL()
	if err != nil {
		return err
	}
	_, err = r.db.Exec(ctx, q, args...)
	return err
}

// Every mutation compares the exact decision read before inventory collection.
func (r repository) change(ctx context.Context, old row, next *row) error {
	where := goqu.Ex{"id": old.ID, "stack_id": old.Instance, "source": old.Source, "status": old.Status,
		"plan_payload": old.Payload}
	if old.Confirmed != nil {
		where["confirmed_at"] = *old.Confirmed
	} else {
		where["confirmed_at"] = nil
	}
	q, args, err := r.db.Dialect().Delete(table).Prepared(true).Where(where).ToSQL()
	if next != nil {
		q, args, err = r.db.Dialect().Update(table).Prepared(true).Set(goqu.Record{
			"status": next.Status, "confirmed_at": next.Confirmed, "confirmed_by": next.Actor, "plan_payload": next.Payload,
			"last_error": next.Error}).Where(where).ToSQL()
	}
	if err != nil {
		return err
	}
	res, err := r.db.Exec(ctx, q, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrConflict
	}
	return err
}
