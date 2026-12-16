package repository

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

const (
	defaultListLimit = 20
	maxListLimit     = 100
	cursorVersion    = 1
)

var _ domain.ArtifactRepository = (*ArtifactRepository)(nil)

// ArtifactRepository reads assistant artifacts from the database.
type ArtifactRepository struct{ db storage.Database }

// NewArtifactRepository creates an assistant artifact catalog repository.
func NewArtifactRepository(db storage.Database) *ArtifactRepository {
	return &ArtifactRepository{db: db}
}

// List returns a stable newest-first artifact page with undated artifacts last.
func (r *ArtifactRepository) List(ctx context.Context, filter domain.ArtifactListFilter) (domain.ArtifactPage, error) {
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
			return domain.ArtifactPage{}, err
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
		return domain.ArtifactPage{}, err
	}

	rows := make([]artifactRow, 0)
	if err = r.db.Select(ctx, &rows, query, args...); err != nil {
		return domain.ArtifactPage{}, fmt.Errorf("list assistant artifacts: %w", err)
	}
	page := domain.ArtifactPage{Artifacts: make([]domain.ArtifactItem, 0, min(len(rows), limit))}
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

// Search returns compact matching artifacts ordered newest first with undated artifacts last.
func (r *ArtifactRepository) Search(
	ctx context.Context, filter domain.ArtifactSearchFilter,
) ([]domain.ArtifactItem, error) {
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

	if query := strings.TrimSpace(filter.Query); query != "" {
		pattern := "%" + escapeSearchLike(strings.ToLower(query)) + "%"
		dataset = dataset.Where(goqu.Or(
			goqu.L("LOWER(artifact.search_text) LIKE ? ESCAPE '!'", pattern),
			goqu.L("LOWER(artifact.label) LIKE ? ESCAPE '!'", pattern),
			goqu.L("LOWER(artifact.summary) LIKE ? ESCAPE '!'", pattern),
			goqu.L("LOWER(artifact.url) LIKE ? ESCAPE '!'", pattern),
			goqu.L("LOWER(chat.title) LIKE ? ESCAPE '!'", pattern),
		))
	}
	if types := normalizeTypes(filter.Types); len(types) > 0 {
		dataset = dataset.Where(goqu.I("artifact.type").In(types))
	}
	stack, service := strings.TrimSpace(filter.Stack), strings.TrimSpace(filter.Service)
	if stack != "" || service != "" {
		resource := r.db.Dialect().From(goqu.T("assistant_artifact_resources").As("resource")).
			Select(goqu.L("1")).Where(goqu.I("resource.artifact_id").Eq(goqu.I("artifact.id")))
		if stack != "" {
			resource = resource.Where(goqu.I("resource.stack").Eq(stack))
		}
		if service != "" {
			resource = resource.Where(goqu.I("resource.service").Eq(service))
		}
		dataset = dataset.Where(goqu.L("EXISTS ?", resource))
	}
	if filter.From != nil {
		dataset = dataset.Where(sortAt.Gte(filter.From.UTC()))
	}
	if filter.To != nil {
		dataset = dataset.Where(sortAt.Lt(filter.To.UTC()))
	}

	limit := filter.Limit
	if limit < 1 || limit > domain.MaxArtifactSearchLimit {
		limit = domain.DefaultArtifactSearchLimit
	}
	nullRank := goqu.Case().When(sortAt.IsNull(), 1).Else(0)
	dataset = dataset.Order(nullRank.Asc(), sortAt.Desc(), goqu.I("artifact.id").Asc()).Limit(uint(limit))
	query, args, err := dataset.ToSQL()
	if err != nil {
		return nil, err
	}
	rows := make([]artifactRow, 0)
	if err = r.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("search assistant artifacts: %w", err)
	}
	items := make([]domain.ArtifactItem, 0, len(rows))
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		items = append(items, row.item())
		ids = append(ids, row.ID)
	}
	resources, err := r.readResources(ctx, ids)
	if err != nil {
		return nil, err
	}
	for index := range items {
		items[index].Resources = resources[items[index].ID]
	}
	return items, nil
}

func (r *ArtifactRepository) readResources(
	ctx context.Context, artifactIDs []string,
) (map[string][]domain.Resource, error) {
	result := make(map[string][]domain.Resource, len(artifactIDs))
	if len(artifactIDs) == 0 {
		return result, nil
	}
	query, args, err := r.db.Dialect().From("assistant_artifact_resources").Prepared(true).
		Select("artifact_id", "stack", "service").Where(goqu.I("artifact_id").In(artifactIDs)).
		Order(goqu.I("artifact_id").Asc(), goqu.I("stack").Asc(), goqu.I("service").Asc()).ToSQL()
	if err != nil {
		return nil, err
	}
	var rows []artifactResourceRow
	if err = r.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("read assistant artifact resources: %w", err)
	}
	for _, row := range rows {
		result[row.ArtifactID] = append(result[row.ArtifactID], domain.Resource{Stack: row.Stack, Service: row.Service})
	}
	return result, nil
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

type artifactResourceRow struct {
	ArtifactID string `db:"artifact_id"`
	Stack      string `db:"stack"`
	Service    string `db:"service"`
}

func (r artifactRow) item() domain.ArtifactItem {
	return domain.ArtifactItem{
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
		return listCursor{}, domain.ErrInvalidArtifactCursor
	}
	var value listCursor
	if err = json.Unmarshal(payload, &value); err != nil || value.Version != cursorVersion || value.ID == "" {
		return listCursor{}, domain.ErrInvalidArtifactCursor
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

func normalizeTypes(types []string) []string {
	result := make([]string, 0, len(types))
	seen := make(map[string]struct{}, len(types))
	for _, artifactType := range types {
		artifactType = strings.TrimSpace(artifactType)
		if artifactType == "" {
			continue
		}
		if _, ok := seen[artifactType]; ok {
			continue
		}
		seen[artifactType] = struct{}{}
		result = append(result, artifactType)
	}
	return result
}

func escapeSearchLike(value string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(value)
}
