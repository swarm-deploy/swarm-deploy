// Package storage owns the application SQLite pools and context transactor.
package storage

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	txsqlx "github.com/Thiht/transactor/sqlx"
	"github.com/jmoiron/sqlx"
	"github.com/pressly/goose/v3"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	sqlitemigrations "github.com/swarm-deploy/swarm-deploy/migrations/sqlite"
	"github.com/uptrace/opentelemetry-go-extra/otelsql"
	"github.com/uptrace/opentelemetry-go-extra/otelsqlx"
	_ "modernc.org/sqlite"
)

const maxReadConnections = 4

// OpenSQLite initializes the database on a local persistent volume.
func OpenSQLite(ctx context.Context, dataDir string) (*SQLXDatabase, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}

	path, err := filepath.Abs(filepath.Join(dataDir, "swarm-deploy.sqlite"))
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create database file: %w", err)
	}
	if err = file.Close(); err != nil {
		return nil, err
	}

	u := url.URL{Scheme: "file", Path: path}
	// DSN pragmas run on EVERY connection, including replacements in the pool.
	u.RawQuery = "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)" +
		"&_time_integer_format=unix_nano&_inttotime=1"
	writer, err := connectDB("sqlite", u.String()+"&_pragma=journal_mode(WAL)&_txlock=immediate")
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	// Serialize internal writes in database/sql instead of competing for SQLite's writer lock.
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	migrations, err := goose.NewProvider(
		goose.DialectSQLite3,
		writer.DB,
		sqlitemigrations.Files,
	)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("initialize SQLite migrations: %w", err)
	}

	if _, err = migrations.Up(ctx); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("initialize SQLite: %w", err)
	}

	reader, err := connectDB("sqlite", u.String()+"&mode=ro")
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("open SQLite readers: %w", err)
	}
	reader.SetMaxOpenConns(maxReadConnections)
	reader.SetMaxIdleConns(maxReadConnections)
	if err = reader.PingContext(ctx); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		return nil, fmt.Errorf("initialize SQLite readers: %w", err)
	}
	tr, get := txsqlx.NewTransactor(writer, txsqlx.NestedTransactionsSavepoints)
	return &SQLXDatabase{reader: reader, writer: writer, get: get, transactor: tr}, nil
}

func connectDB(driver, dsn string) (*sqlx.DB, error) {
	tp, enabled := tracing.GetTracerProvider()
	if !enabled {
		return sqlx.Open(driver, dsn)
	}

	return otelsqlx.Connect(driver, dsn, otelsql.WithTracerProvider(sqlTracerProvider{tp}))
}
