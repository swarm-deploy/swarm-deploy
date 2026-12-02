package artifact

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

const (
	defaultListLimit = 20
	maxListLimit     = 100
	cursorVersion    = 1
)

// ErrInvalidCursor means an artifact list cursor is malformed or unsupported.
var ErrInvalidCursor = errors.New("invalid assistant artifact cursor")

// SQLRepository reads assistant artifacts from SQLite.
type SQLRepository struct{ db storage.Database }

// NewSQLRepository creates an assistant artifact catalog repository.
func NewSQLRepository(db storage.Database) *SQLRepository { return &SQLRepository{db: db} }

// List returns a stable newest-first artifact page with undated artifacts last.
func (r *SQLRepository) List(ctx context.Context, filter ListFilter) (Page, error) {
	artifactTable := goqu.T("assistant_artifacts").As("artifact")
	chatTable := goqu.T("assistant_chats").As("chat")
	sortAt := goqu.COALESCE(
		goqu.I("artifact.occurred_at"),
		goqu.I("artifact.created_at"),
		goqu.I("artifact.updated_at"),
	)
	dataset := r.db.Dialect().From(artifactTable).Prepared(true).
		Join(chatTable, goqu.On(goqu.I("chat.id").Eq(goqu.I("artifact.chat_id")))).
		Select(
			goqu.I("artifact.id").As("id"),
			goqu.I("artifact.type").As("type"),
			goqu.I("artifact.label").As("label"),
			goqu.I("artifact.summary").As("summary"),
			goqu.I("artifact.url").As("url"),
			goqu.I("artifact.chat_id").As("source_chat_id"),
			goqu.I("chat.title").As("source_chat_title"),
			goqu.I("artifact.turn_sequence").As("turn_sequence"),
			goqu.I("artifact.occurred_at").As("occurred_at"),
			goqu.I("artifact.created_at").As("created_at"),
			goqu.I("artifact.updated_at").As("updated_at"),
			sortAt.As("sort_at"),
		)

	if filter.Cursor != "" {
		cursor, err := decodeCursor(filter.Cursor)
		if err != nil {
			return Page{}, err
		}
		if cursor.SortAt == nil {
			dataset = dataset.Where(
				sortAt.IsNull(),
				goqu.I("artifact.id").Gt(cursor.ID),
			)
		} else {
			dataset = dataset.Where(goqu.Or(
				sortAt.Lt(*cursor.SortAt),
				goqu.And(sortAt.Eq(*cursor.SortAt), goqu.I("artifact.id").Gt(cursor.ID)),
				sortAt.IsNull(),
			))
		}
	}

	limit := filter.Limit
	if limit < 1 || limit > maxListLimit {
		limit = defaultListLimit
	}
	nullRank := goqu.Case().When(sortAt.IsNull(), 1).Else(0)
	dataset = dataset.Order(nullRank.Asc(), sortAt.Desc(), goqu.I("artifact.id").Asc()).Limit(uint(limit + 1))
	query, args, err := dataset.ToSQL()
	if err != nil {
		return Page{}, err
	}

	rows := make([]artifactRow, 0)
	if err = r.db.Select(ctx, &rows, query, args...); err != nil {
		return Page{}, fmt.Errorf("list assistant artifacts: %w", err)
	}
	page := Page{Artifacts: make([]Item, 0, min(len(rows), limit))}
	visible := rows
	if len(rows) > limit {
		visible = rows[:limit]
		last := visible[len(visible)-1]
		page.NextCursor = encodeCursor(last.SortAt, last.ID)
	}
	for _, row := range visible {
		page.Artifacts = append(page.Artifacts, row.item())
	}
	return page, nil
}

type artifactRow struct {
	ID              string        `db:"id"`
	Type            string        `db:"type"`
	Label           string        `db:"label"`
	Summary         string        `db:"summary"`
	URL             string        `db:"url"`
	SourceChatID    string        `db:"source_chat_id"`
	SourceChatTitle string        `db:"source_chat_title"`
	TurnSequence    sql.NullInt64 `db:"turn_sequence"`
	OccurredAt      sql.NullTime  `db:"occurred_at"`
	CreatedAt       sql.NullTime  `db:"created_at"`
	UpdatedAt       sql.NullTime  `db:"updated_at"`
	SortAt          sql.NullInt64 `db:"sort_at"`
}

func (r artifactRow) item() Item {
	return Item{
		ID: r.ID, Type: r.Type, Label: r.Label, Summary: r.Summary, URL: r.URL,
		SourceChatID: r.SourceChatID, SourceChatTitle: r.SourceChatTitle,
		TurnSequence: optionalInt(r.TurnSequence), OccurredAt: optionalTime(r.OccurredAt),
		CreatedAt: optionalTime(r.CreatedAt), UpdatedAt: optionalTime(r.UpdatedAt),
	}
}

type listCursor struct {
	Version int    `json:"v"`
	SortAt  *int64 `json:"sort_at"`
	ID      string `json:"id"`
}

func encodeCursor(sortAt sql.NullInt64, id string) string {
	var timestamp *int64
	if sortAt.Valid {
		value := sortAt.Int64
		timestamp = &value
	}
	payload, _ := json.Marshal(listCursor{Version: cursorVersion, SortAt: timestamp, ID: id})
	return base64.RawURLEncoding.EncodeToString(payload)
}

func decodeCursor(encoded string) (listCursor, error) {
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return listCursor{}, ErrInvalidCursor
	}
	var value listCursor
	if err = json.Unmarshal(payload, &value); err != nil || value.Version != cursorVersion || value.ID == "" {
		return listCursor{}, ErrInvalidCursor
	}
	return value, nil
}

func optionalInt(value sql.NullInt64) *int {
	if !value.Valid {
		return nil
	}
	result := int(value.Int64)
	return &result
}

func optionalTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	result := value.Time.UTC()
	return &result
}
