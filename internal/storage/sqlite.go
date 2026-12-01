// Package storage owns the application SQLite pools and context transactor.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	txsqlx "github.com/Thiht/transactor/sqlx"
	"github.com/jmoiron/sqlx"
	"github.com/pressly/goose/v3"
	goosedatabase "github.com/pressly/goose/v3/database"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	assistantmigrations "github.com/swarm-deploy/swarm-deploy/migrations/assistant"
	sqlitemigrations "github.com/swarm-deploy/swarm-deploy/migrations/sqlite"
	"github.com/uptrace/opentelemetry-go-extra/otelsql"
	"github.com/uptrace/opentelemetry-go-extra/otelsqlx"
	_ "modernc.org/sqlite"
)

const (
	maxReadConnections             = 4
	assistantMigrationVersionTable = "assistant_goose_db_version"
)

// SQLiteDatabases contains normalized logical database roles and closes unique physical databases once.
type SQLiteDatabases struct {
	// Default is the primary application database.
	Default Database
	// Assistant stores assistant-owned persistence.
	Assistant Database

	closeOnce sync.Once
	closeErr  error
}

// OpenSQLite initializes the database on a local persistent volume.
func OpenSQLite(ctx context.Context, dataDir string) (*SQLXDatabase, error) {
	path, err := filepath.Abs(filepath.Join(dataDir, "swarm-deploy.sqlite"))
	if err != nil {
		return nil, err
	}
	databases, err := OpenSQLiteDatabases(ctx, path, path)
	if err != nil {
		return nil, err
	}
	database, ok := databases.Default.(*SQLXDatabase)
	if !ok {
		_ = databases.Close()
		return nil, errors.New("default SQLite database has unexpected implementation")
	}
	return database, nil
}

// OpenSQLiteDatabases opens the default and assistant roles, sharing one connection when paths are identical.
func OpenSQLiteDatabases(ctx context.Context, defaultPath, assistantPath string) (*SQLiteDatabases, error) {
	defaultPath, err := canonicalSQLitePath(defaultPath)
	if err != nil {
		return nil, fmt.Errorf("resolve default database path: %w", err)
	}
	assistantPath, err = canonicalSQLitePath(assistantPath)
	if err != nil {
		return nil, fmt.Errorf("resolve assistant database path: %w", err)
	}

	defaultDB, err := openSQLiteFile(ctx, defaultPath, sqlitemigrations.Files, "")
	if err != nil {
		return nil, fmt.Errorf("open default database: %w", err)
	}
	if defaultPath == assistantPath {
		if err = migrateSQLite(ctx, defaultDB.writer, assistantmigrations.Files, assistantMigrationVersionTable); err != nil {
			_ = defaultDB.Close()
			return nil, fmt.Errorf("migrate assistant database: %w", err)
		}
		if err = validateAssistantSchema(ctx, defaultDB.writer); err != nil {
			_ = defaultDB.Close()
			return nil, fmt.Errorf("validate assistant database: %w", err)
		}
		return newSQLiteDatabases(defaultDB, defaultDB), nil
	}

	assistantDB, err := openSQLiteFile(
		ctx, assistantPath, assistantmigrations.Files, assistantMigrationVersionTable,
	)
	if err != nil {
		_ = defaultDB.Close()
		return nil, fmt.Errorf("open assistant database: %w", err)
	}
	if err = validateAssistantSchema(ctx, assistantDB.writer); err != nil {
		_ = assistantDB.Close()
		_ = defaultDB.Close()
		return nil, fmt.Errorf("validate assistant database: %w", err)
	}
	return newSQLiteDatabases(defaultDB, assistantDB), nil
}

func newSQLiteDatabases(defaultDB, assistantDB Database) *SQLiteDatabases {
	return &SQLiteDatabases{Default: defaultDB, Assistant: assistantDB}
}

// Close closes each unique physical database exactly once.
func (d *SQLiteDatabases) Close() error {
	d.closeOnce.Do(func() {
		if d.Default == d.Assistant {
			d.closeErr = d.Default.Close()
			return
		}
		d.closeErr = errors.Join(d.Assistant.Close(), d.Default.Close())
	})
	return d.closeErr
}

func canonicalSQLitePath(path string) (string, error) {
	path, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	if info, statErr := os.Stat(path); statErr == nil {
		if info.IsDir() {
			return "", fmt.Errorf("%s is a directory", path)
		}
		return filepath.EvalSymlinks(path)
	} else if !os.IsNotExist(statErr) {
		return "", statErr
	}

	parent := filepath.Dir(path)
	if err = os.MkdirAll(parent, 0o700); err != nil {
		return "", fmt.Errorf("create database directory: %w", err)
	}
	parent, err = filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

func openSQLiteFile(ctx context.Context, path string, migrationFS fs.FS, versionTable string) (*SQLXDatabase, error) {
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
	if err = migrateSQLite(ctx, writer, migrationFS, versionTable); err != nil {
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

func migrateSQLite(ctx context.Context, writer *sqlx.DB, migrationFS fs.FS, versionTable string) error {
	var (
		migrations *goose.Provider
		err        error
	)
	if versionTable == "" {
		migrations, err = goose.NewProvider(goose.DialectSQLite3, writer.DB, migrationFS)
	} else {
		store, storeErr := goosedatabase.NewStore(goose.DialectSQLite3, versionTable)
		if storeErr != nil {
			return fmt.Errorf("initialize migration store: %w", storeErr)
		}
		migrations, err = goose.NewProvider("", writer.DB, migrationFS, goose.WithStore(store))
	}
	if err != nil {
		return fmt.Errorf("initialize SQLite migrations: %w", err)
	}
	if _, err = migrations.Up(ctx); err != nil {
		return err
	}
	return nil
}

func connectDB(driver, dsn string) (*sqlx.DB, error) {
	tp, enabled := tracing.GetTracerProvider()
	if !enabled {
		return sqlx.Open(driver, dsn)
	}

	return otelsqlx.Connect(driver, dsn, otelsql.WithTracerProvider(sqlTracerProvider{tp}))
}
