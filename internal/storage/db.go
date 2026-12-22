package storage

import (
	"context"
	"database/sql"
	"errors"

	txsqlx "github.com/Thiht/transactor/sqlx"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/sqlite3"
	"github.com/jmoiron/sqlx"
)

// Database provides context-aware database operations.
type Database interface {
	// Dialect returns the SQL builder dialect used by the database.
	Dialect() goqu.DialectWrapper
	// WithinTransaction runs fn inside the active transaction carried by ctx, or
	// opens a new transaction when ctx is not transactional.
	WithinTransaction(ctx context.Context, fn func(context.Context) error) error
	// Get reads at most one row into dest. Queries outside a transaction must be read-only.
	Get(ctx context.Context, dest any, query string, args ...any) error
	// Select reads rows into dest. Queries outside a transaction must be read-only.
	Select(ctx context.Context, dest any, query string, args ...any) error
	// Exec executes a statement using the active transaction or the writer pool.
	Exec(ctx context.Context, query string, args ...any) (sql.Result, error)
	// Close releases database connections.
	Close() error
}

// SQLXDatabase owns separate reader and writer pools and one context-aware transaction manager.
type SQLXDatabase struct {
	path       string
	reader     *sqlx.DB
	writer     *sqlx.DB
	get        txsqlx.DBGetter
	transactor *txsqlx.Transactor
}

var _ Database = (*SQLXDatabase)(nil)

// Dialect returns the SQLite SQL builder dialect.
func (s *SQLXDatabase) Dialect() goqu.DialectWrapper {
	return goqu.Dialect("sqlite3")
}

// WithinTransaction runs fn inside the active transaction carried by ctx, or
// opens a new transaction when ctx is not transactional.
func (s *SQLXDatabase) WithinTransaction(ctx context.Context, fn func(context.Context) error) error {
	if s.transactor.IsWithinTransaction(ctx) {
		return fn(ctx)
	}
	return s.transactor.WithinTransaction(ctx, fn)
}

// Get executes a query expected to return at most one row and scans it into dest
// using the active transaction or the read-only pool. dest is typically a
// pointer to a struct with `db` tags, or a pointer to a single scalar value.
func (s *SQLXDatabase) Get(ctx context.Context, dest any, query string, args ...any) error {
	return s.readDB(ctx).GetContext(ctx, dest, query, args...)
}

// Select executes a query and scans all rows into dest using the active transaction
// or the read-only pool. dest must be a pointer to a slice, whose element type
// is typically a struct with `db` tags, or a single scalar value.
func (s *SQLXDatabase) Select(ctx context.Context, dest any, query string, args ...any) error {
	return s.readDB(ctx).SelectContext(ctx, dest, query, args...)
}

func (s *SQLXDatabase) readDB(ctx context.Context) txsqlx.DB {
	if s.transactor.IsWithinTransaction(ctx) {
		return s.get(ctx)
	}
	return s.reader
}

// Exec executes a statement using the active transaction or the writer pool.
func (s *SQLXDatabase) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return s.get(ctx).ExecContext(ctx, query, args...)
}

// Close releases connections after application workers have stopped.
func (s *SQLXDatabase) Close() error { return errors.Join(s.reader.Close(), s.writer.Close()) }
