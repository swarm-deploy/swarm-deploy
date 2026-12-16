package storage

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/jmoiron/sqlx"
)

const (
	secondPrimaryKeyColumn = 2
	thirdPrimaryKeyColumn  = 3
)

type sqliteColumn struct {
	Name       string  `db:"name"`
	Type       string  `db:"type"`
	NotNull    int     `db:"not_null"`
	Default    *string `db:"dflt_value"`
	PrimaryKey int     `db:"pk"`
}

type expectedSQLiteColumn struct {
	name       string
	typeName   string
	notNull    bool
	primaryKey int
	defaultSQL string
}

var assistantTableColumns = map[string][]expectedSQLiteColumn{
	"assistant_chats": {
		{name: "id", typeName: "TEXT", notNull: true, primaryKey: 1},
		{name: "title", typeName: "TEXT", notNull: true},
		{name: "created_at", typeName: "TIMESTAMP", notNull: true},
		{name: "updated_at", typeName: "TIMESTAMP", notNull: true},
		{name: "input_tokens", typeName: "INTEGER"},
		{name: "output_tokens", typeName: "INTEGER"},
		{name: "total_tokens", typeName: "INTEGER"},
		{name: "created_by", typeName: "TEXT"},
		{name: "unread", typeName: "BOOLEAN", notNull: true, defaultSQL: "FALSE"},
		{name: "primary_artifact", typeName: "TEXT"},
		{name: "read_only", typeName: "BOOLEAN", notNull: true, defaultSQL: "FALSE"},
		{name: "incident_investigation", typeName: "BOOLEAN", notNull: true, defaultSQL: "FALSE"},
	},
	"assistant_turns": {
		{name: "chat_id", typeName: "TEXT", notNull: true, primaryKey: 1},
		{name: "sequence", typeName: "INTEGER", notNull: true, primaryKey: secondPrimaryKeyColumn},
		{name: "payload", typeName: "TEXT", notNull: true},
		{name: "created_at", typeName: "TIMESTAMP"},
	},
	"assistant_artifacts": {
		{name: "id", typeName: "TEXT", notNull: true, primaryKey: 1},
		{name: "chat_id", typeName: "TEXT", notNull: true},
		{name: "turn_sequence", typeName: "INTEGER"},
		{name: "type", typeName: "TEXT", notNull: true},
		{name: "logical_key", typeName: "TEXT"},
		{name: "label", typeName: "TEXT", notNull: true},
		{name: "summary", typeName: "TEXT", notNull: true, defaultSQL: "''"},
		{name: "search_text", typeName: "TEXT", notNull: true, defaultSQL: "''"},
		{name: "url", typeName: "TEXT", notNull: true, defaultSQL: "''"},
		{name: "payload", typeName: "TEXT", notNull: true, defaultSQL: "'{}'"},
		{name: "occurred_at", typeName: "TIMESTAMP"},
		{name: "created_at", typeName: "TIMESTAMP"},
		{name: "updated_at", typeName: "TIMESTAMP"},
	},
	"assistant_artifact_resources": {
		{name: "artifact_id", typeName: "TEXT", notNull: true, primaryKey: 1},
		{name: "stack", typeName: "TEXT", notNull: true, primaryKey: secondPrimaryKeyColumn},
		{name: "service", typeName: "TEXT", notNull: true, primaryKey: thirdPrimaryKeyColumn},
	},
	"assistant_rag_embeddings": {
		{name: "stack", typeName: "TEXT", notNull: true, primaryKey: 1},
		{name: "service", typeName: "TEXT", notNull: true, primaryKey: secondPrimaryKeyColumn},
		{name: "embedding_model", typeName: "TEXT", notNull: true},
		{name: "document_version", typeName: "INTEGER", notNull: true},
		{name: "document_hash", typeName: "TEXT", notNull: true},
		{name: "dimensions", typeName: "INTEGER", notNull: true},
		{name: "embedding", typeName: "TEXT", notNull: true},
		{name: "updated_at", typeName: "TIMESTAMP", notNull: true},
		{name: "endpoint_hash", typeName: "TEXT", notNull: true, defaultSQL: "''"},
	},
	"assistant_rag_metadata": {
		{name: "id", typeName: "INTEGER", primaryKey: 1},
		{name: "embedding_model", typeName: "TEXT", notNull: true},
		{name: "endpoint_hash", typeName: "TEXT", notNull: true},
		{name: "document_version", typeName: "INTEGER", notNull: true},
		{name: "dimensions", typeName: "INTEGER", notNull: true},
	},
}

var assistantTableChecks = map[string][]string{
	"assistant_chats": {
		"check(typeof(created_at)='integer')",
		"check(typeof(updated_at)='integer')",
		"(input_tokensisnullandoutput_tokensisnullandtotal_tokensisnull)or" +
			"(input_tokensisnotnullandoutput_tokensisnotnullandtotal_tokensisnotnull)",
	},
	"assistant_turns": {"check(json_valid(payload))"},
	"assistant_rag_embeddings": {
		"check(dimensions>0)", "check(json_valid(embedding))", "check(typeof(updated_at)='integer')",
	},
	"assistant_rag_metadata": {"check(id=1)", "check(dimensions>0)"},
}

func validateAssistantSchema(ctx context.Context, db *sqlx.DB) error {
	for table, expected := range assistantTableColumns {
		if err := validateAssistantTable(ctx, db, table, expected); err != nil {
			return err
		}
	}
	if err := validateAssistantChatIndex(ctx, db); err != nil {
		return err
	}
	return validateAssistantTurnsForeignKey(ctx, db)
}

func validateAssistantTable(
	ctx context.Context, db *sqlx.DB, table string, expected []expectedSQLiteColumn,
) error {
	var columns []sqliteColumn
	if err := db.SelectContext(
		ctx, &columns, "SELECT name, type, `notnull` AS not_null, dflt_value, pk FROM pragma_table_info(?)", table,
	); err != nil {
		return fmt.Errorf("inspect %s columns: %w", table, err)
	}
	if len(columns) != len(expected) {
		return fmt.Errorf("table %s has %d columns, expected %d", table, len(columns), len(expected))
	}
	actual := make(map[string]sqliteColumn, len(columns))
	for _, column := range columns {
		actual[column.Name] = column
	}
	for _, want := range expected {
		column, found := actual[want.name]
		if !found {
			return fmt.Errorf("table %s is missing column %s", table, want.name)
		}
		if !strings.EqualFold(column.Type, want.typeName) || column.NotNull != boolInt(want.notNull) ||
			column.PrimaryKey != want.primaryKey {
			return fmt.Errorf("table %s column %s has incompatible definition", table, want.name)
		}
		if want.defaultSQL != "" && (column.Default == nil || !strings.EqualFold(*column.Default, want.defaultSQL)) {
			return fmt.Errorf("table %s column %s has incompatible default", table, want.name)
		}
	}

	var createSQL string
	if err := db.GetContext(
		ctx, &createSQL, "SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?", table,
	); err != nil {
		return fmt.Errorf("inspect %s constraints: %w", table, err)
	}
	normalized := normalizeSchemaSQL(createSQL)
	for _, check := range assistantTableChecks[table] {
		if !strings.Contains(normalized, check) {
			return fmt.Errorf("table %s is missing expected constraint %s", table, check)
		}
	}
	return nil
}

func validateAssistantChatIndex(ctx context.Context, db *sqlx.DB) error {
	type indexDefinition struct {
		Unique  int `db:"is_unique"`
		Partial int `db:"partial"`
	}
	var definitions []indexDefinition
	if err := db.SelectContext(
		ctx, &definitions,
		"SELECT `unique` AS is_unique, partial FROM pragma_index_list(?) WHERE name = ?",
		"assistant_chats", "idx_chat_updated",
	); err != nil {
		return fmt.Errorf("inspect idx_chat_updated definition: %w", err)
	}
	if len(definitions) != 1 || definitions[0].Unique != 0 || definitions[0].Partial != 0 {
		return fmt.Errorf("index idx_chat_updated has incompatible definition")
	}

	type indexColumn struct {
		Sequence int    `db:"seqno"`
		CID      int    `db:"cid"`
		Name     string `db:"name"`
		Desc     int    `db:"desc"`
		Key      int    `db:"key"`
	}
	var columns []indexColumn
	if err := db.SelectContext(
		ctx, &columns, "SELECT seqno, cid, name, desc, key FROM pragma_index_xinfo(?) WHERE key = 1", "idx_chat_updated",
	); err != nil {
		return fmt.Errorf("inspect idx_chat_updated: %w", err)
	}
	sort.Slice(columns, func(i, j int) bool { return columns[i].Sequence < columns[j].Sequence })
	if len(columns) != 2 || columns[0].Name != "updated_at" || columns[0].Desc != 1 || columns[1].Name != "id" {
		return fmt.Errorf("index idx_chat_updated has incompatible definition")
	}
	return nil
}

func validateAssistantTurnsForeignKey(ctx context.Context, db *sqlx.DB) error {
	type foreignKey struct {
		Table    string `db:"table"`
		From     string `db:"from"`
		To       string `db:"to"`
		OnDelete string `db:"on_delete"`
	}
	var keys []foreignKey
	if err := db.SelectContext(
		ctx, &keys, "SELECT `table`, `from`, `to`, on_delete FROM pragma_foreign_key_list(?)", "assistant_turns",
	); err != nil {
		return fmt.Errorf("inspect assistant_turns foreign keys: %w", err)
	}
	if len(keys) != 1 || keys[0].Table != "assistant_chats" || keys[0].From != "chat_id" ||
		keys[0].To != "id" || !strings.EqualFold(keys[0].OnDelete, "CASCADE") {
		return fmt.Errorf("table assistant_turns has incompatible foreign key")
	}
	return nil
}

func normalizeSchemaSQL(value string) string {
	return strings.Map(func(char rune) rune {
		if unicode.IsSpace(char) || char == '`' || char == '"' {
			return -1
		}
		return unicode.ToLower(char)
	}, value)
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
