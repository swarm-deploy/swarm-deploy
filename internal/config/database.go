package config

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// DatabaseSpec configures SQLite storage for the application and the assistant.
type DatabaseSpec struct {
	// Default optionally sets the path to the primary database.
	Default *DatabaseConnectionSpec `yaml:"default,omitempty"`
	// Assistant optionally sets the path to a separate assistant database.
	Assistant *DatabaseConnectionSpec `yaml:"assistant,omitempty"`
}

// DatabaseConnectionSpec configures one SQLite file.
type DatabaseConnectionSpec struct {
	// DSN is the SQLite file path, resolved relative to the runtime configuration.
	DSN string `yaml:"dsn"`
}

func (d *DatabaseSpec) resolvePaths(configDir string, assistantEnabled bool) error {
	var err error
	d.Default, err = resolveDatabaseConnection(configDir, d.Default)
	if err != nil {
		return fmt.Errorf("database.default.dsn: %w", err)
	}
	if !assistantEnabled {
		d.Assistant = nil
	}
	d.Assistant, err = resolveDatabaseConnection(configDir, d.Assistant)
	if err != nil {
		return fmt.Errorf("database.assistant.dsn: %w", err)
	}
	return nil
}

func resolveDatabaseConnection(configDir string, connection *DatabaseConnectionSpec) (*DatabaseConnectionSpec, error) {
	if connection == nil {
		return &DatabaseConnectionSpec{}, nil
	}
	path := strings.TrimSpace(connection.DSN)
	if path == "" {
		return nil, errors.New("must not be empty")
	}
	parsed, parseErr := url.Parse(path)
	if path == ":memory:" || (parseErr == nil && parsed.Scheme != "") {
		return nil, errors.New("must be a SQLite file path")
	}
	if strings.HasSuffix(path, string(filepath.Separator)) {
		return nil, errors.New("must be a SQLite file path, not a directory")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(configDir, path)
	}
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve path: %w", err)
	}
	return &DatabaseConnectionSpec{DSN: absolutePath}, nil
}
