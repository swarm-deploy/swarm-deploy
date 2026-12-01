// Package assistantmigrations provides the embedded assistant SQLite schema migrations.
package assistantmigrations

import "embed"

// Files contains the assistant SQLite migrations consumed by goose.
//
//go:embed *.sql
var Files embed.FS
