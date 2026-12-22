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
	"slices"

	txsqlx "github.com/Thiht/transactor/sqlx"
	"github.com/doug-martin/goqu/v9"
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
	primarySQLiteFilename          = "swarm-deploy.sqlite"
	assistantMigrationVersionTable = "assistant_goose_db_version"
)

// SQLiteDatabases holds the SQLite connections used by the application.
type SQLiteDatabases struct {
	// Default is the primary application database.
	Default *SQLXDatabase
	// Assistant stores assistant-owned data and can share Default. It is nil on a dedicated database error.
	Assistant *SQLXDatabase
	// AssistantError reports failure to open or migrate a dedicated file. Default remains usable.
	AssistantError error
}

// OpenSQLite opens the primary SQLite file and applies the application migrations.
func OpenSQLite(ctx context.Context, dataDir string) (*SQLXDatabase, error) {
	return openPrimarySQLite(ctx, filepath.Join(dataDir, primarySQLiteFilename))
}

func openPrimarySQLite(ctx context.Context, path string) (*SQLXDatabase, error) {
	path, err := canonicalSQLitePath(path)
	if err != nil {
		return nil, fmt.Errorf("resolve primary database path: %w", err)
	}
	return openSQLiteFile(ctx, path, func(ctx context.Context, writer *sqlx.DB) error {
		return migrateSQLite(ctx, writer, sqlitemigrations.Files, "")
	})
}

// OpenSQLiteDatabases opens the primary database and initializes assistant storage when enabled.
func OpenSQLiteDatabases(
	ctx context.Context, dataDir, defaultPath, assistantPath string, assistantEnabled bool,
) (*SQLiteDatabases, error) {
	if defaultPath == "" {
		defaultPath = filepath.Join(dataDir, primarySQLiteFilename)
	}
	defaultDB, err := openPrimarySQLite(ctx, defaultPath)
	if err != nil {
		return nil, fmt.Errorf("open primary database: %w", err)
	}
	databases := &SQLiteDatabases{Default: defaultDB, Assistant: defaultDB}
	if !assistantEnabled {
		return databases, nil
	}
	if assistantPath != "" {
		path, pathErr := canonicalSQLitePath(assistantPath)
		if pathErr != nil {
			return &SQLiteDatabases{
				Default: defaultDB, AssistantError: fmt.Errorf("resolve assistant database path: %w", pathErr),
			}, nil
		}
		if path != defaultDB.path {
			databases.Assistant, databases.AssistantError = openSQLiteFile(ctx, path, migrateDedicatedAssistantSQLite)
			if ctx.Err() != nil {
				_ = databases.Close()
				return nil, ctx.Err()
			}
			return databases, nil
		}
	}
	if err = migrateAssistantSQLite(ctx, defaultDB.writer); err != nil {
		_ = defaultDB.Close()
		return nil, fmt.Errorf("migrate shared assistant database: %w", err)
	}
	return databases, nil
}

// Close releases both connections when each role has its own file.
func (d *SQLiteDatabases) Close() error {
	if d.Assistant == nil || d.Default == d.Assistant {
		return d.Default.Close()
	}
	return errors.Join(d.Assistant.Close(), d.Default.Close())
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

func openSQLiteFile(
	ctx context.Context, path string, migrate func(context.Context, *sqlx.DB) error,
) (*SQLXDatabase, error) {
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
	if err = migrate(ctx, writer); err != nil {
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
	return &SQLXDatabase{path: path, reader: reader, writer: writer, get: get, transactor: tr}, nil
}

func migrateAssistantSQLite(ctx context.Context, writer *sqlx.DB) error {
	return migrateSQLite(ctx, writer, assistantmigrations.Files, assistantMigrationVersionTable)
}

func migrateDedicatedAssistantSQLite(ctx context.Context, writer *sqlx.DB) error {
	// Only the primary migration history can vouch for a schema without assistant history.
	query, args, err := goqu.Dialect("sqlite3").From("sqlite_schema").Select("name").
		Where(goqu.L("name NOT GLOB ?", "sqlite_*")).Prepared(true).ToSQL()
	if err != nil {
		return fmt.Errorf("build schema inspection: %w", err)
	}
	var objects []string
	if err = writer.SelectContext(ctx, &objects, query, args...); err != nil {
		return fmt.Errorf("inspect assistant migration history: %w", err)
	}
	if len(objects) > 0 && !slices.Contains(objects, assistantMigrationVersionTable) {
		return errors.New("existing SQLite database has no assistant migration history")
	}
	return migrateAssistantSQLite(ctx, writer)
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
