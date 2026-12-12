package repository

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

var _ domain.ConversationHistoryRepository = (*ConversationHistoryRepository)(nil)

// ConversationHistoryRepository stores chat metadata and ordered turns in a shared database.
type ConversationHistoryRepository struct{ db storage.Database }

// NewConversationHistoryRepository creates a conversation history repository.
func NewConversationHistoryRepository(db storage.Database) *ConversationHistoryRepository {
	return &ConversationHistoryRepository{db: db}
}

// ReadChats returns metadata without loading conversation turns.
func (s *ConversationHistoryRepository) ReadChats(ctx context.Context) ([]domain.ChatSummary, error) {
	query, _, err := s.db.Dialect().From("assistant_chats").Prepared(true).
		Select(chatColumns...).Order(goqu.I("updated_at").Desc(), goqu.I("id").Asc()).ToSQL()
	if err != nil {
		return nil, err
	}
	var rows []chatRow
	if err = s.db.Select(ctx, &rows, query); err != nil {
		return nil, err
	}
	result := make([]domain.ChatSummary, 0, len(rows))
	for _, row := range rows {
		summary, summaryErr := row.summary()
		if summaryErr != nil {
			return nil, summaryErr
		}
		result = append(result, summary)
	}
	return result, nil
}

// ReadChat reads metadata and turns from one consistent query snapshot.
func (s *ConversationHistoryRepository) ReadChat(ctx context.Context, id string) (domain.Chat, bool, error) {
	query, args, err := s.db.Dialect().From(goqu.T("assistant_chats").As("chat")).Prepared(true).
		LeftJoin(
			goqu.T("assistant_turns").As("turn"),
			goqu.On(goqu.I("turn.chat_id").Eq(goqu.I("chat.id"))),
		).
		Select(
			goqu.I("chat.id").As("id"),
			goqu.I("chat.title").As("title"),
			goqu.I("chat.created_at").As("created_at"),
			goqu.I("chat.created_by").As("created_by"),
			goqu.I("chat.updated_at").As("updated_at"),
			goqu.I("chat.unread").As("unread"),
			goqu.I("chat.input_tokens").As("input_tokens"),
			goqu.I("chat.output_tokens").As("output_tokens"),
			goqu.I("chat.total_tokens").As("total_tokens"),
			goqu.I("chat.primary_artifact").As("primary_artifact"),
			goqu.I("chat.read_only").As("read_only"),
			goqu.I("chat.incident_investigation").As("incident_investigation"),
			goqu.I("turn.sequence").As("turn_sequence"),
			goqu.I("turn.created_at").As("turn_created_at"),
			goqu.I("turn.payload").As("turn_payload"),
		).
		Where(goqu.I("chat.id").Eq(id)).
		Order(goqu.I("turn.sequence").Asc()).
		ToSQL()
	if err != nil {
		return domain.Chat{}, false, err
	}
	var rows []chatTurnRow
	if err = s.db.Select(ctx, &rows, query, args...); err != nil {
		return domain.Chat{}, false, err
	}
	if len(rows) == 0 {
		return domain.Chat{}, false, nil
	}
	meta, err := rows[0].summary()
	if err != nil {
		return domain.Chat{}, false, err
	}
	chat := domain.Chat{
		ID: meta.ID, Title: meta.Title, CreatedAt: meta.CreatedAt, CreatedBy: rows[0].CreatedBy.String,
		UpdatedAt: meta.UpdatedAt, Unread: meta.Unread, ReadOnly: meta.ReadOnly, Usage: meta.Usage,
		IncidentInvestigation: meta.IncidentInvestigation, PrimaryArtifact: meta.PrimaryArtifact,
		Turns: make([]domain.Turn, 0, len(rows)),
	}
	for _, row := range rows {
		if !row.TurnSequence.Valid {
			continue
		}
		var turn domain.Turn
		if err = json.Unmarshal(row.TurnPayload, &turn); err != nil {
			return domain.Chat{}, false, err
		}
		turn.Sequence = int(row.TurnSequence.Int64)
		if row.TurnCreatedAt.Valid {
			turn.CreatedAt = row.TurnCreatedAt.Time.UTC()
		}
		chat.Turns = append(chat.Turns, turn)
	}
	return chat, true, nil
}

// ReadChatMetadata reads a single chat without loading its turns.
func (s *ConversationHistoryRepository) ReadChatMetadata(
	ctx context.Context, id string,
) (domain.Chat, bool, error) {
	query, args, err := s.db.Dialect().From("assistant_chats").Prepared(true).
		Select(chatColumns...).SelectAppend("created_by").Where(goqu.Ex{"id": id}).ToSQL()
	if err != nil {
		return domain.Chat{}, false, err
	}
	var row chatRow
	err = s.db.Get(ctx, &row, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Chat{}, false, nil
	}
	if err != nil {
		return domain.Chat{}, false, err
	}
	meta, err := row.summary()
	if err != nil {
		return domain.Chat{}, false, err
	}
	return domain.Chat{ID: meta.ID, Title: meta.Title, CreatedAt: meta.CreatedAt, CreatedBy: row.CreatedBy.String,
		UpdatedAt: meta.UpdatedAt, Unread: meta.Unread, ReadOnly: meta.ReadOnly, Usage: meta.Usage,
		IncidentInvestigation: meta.IncidentInvestigation, PrimaryArtifact: meta.PrimaryArtifact}, true, nil
}

// MarkRead clears unread only when sequence still identifies the latest assistant reply.
func (s *ConversationHistoryRepository) MarkRead(ctx context.Context, id string, sequence int) error {
	dialect := s.db.Dialect()
	latestReply := dialect.From("assistant_turns").Select(goqu.MAX("sequence")).
		Where(goqu.Ex{"chat_id": id}, goqu.L("json_extract(payload, '$.role')").Eq("assistant"))
	query, args, err := dialect.Update("assistant_chats").Prepared(true).
		Set(goqu.Record{"unread": false}).
		Where(goqu.Ex{"id": id, "unread": true}, goqu.L("(?)", latestReply).Eq(sequence)).ToSQL()
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, query, args...)
	return err
}

func (s *ConversationHistoryRepository) saveArtifacts(
	ctx context.Context,
	chatID string,
	sequence int,
	turnCreatedAt time.Time,
	artifacts []domain.Artifact,
) error {
	for index, artifact := range artifacts {
		artifactID := strings.TrimSpace(artifact.ID)
		if artifactID == "" {
			artifactID = uuid.NewSHA1(
				uuid.NameSpaceOID,
				[]byte(fmt.Sprintf("%s\x00%d\x00%d", chatID, sequence, index)),
			).String()
		}
		createdAt := turnCreatedAt
		if artifact.CreatedAt != nil {
			createdAt = artifact.CreatedAt.UTC()
		}
		record := goqu.Record{
			"id": artifactID, "chat_id": chatID, "turn_sequence": sequence,
			"type": string(artifact.Type), "label": artifact.Label, "summary": artifact.Summary,
			"url": artifact.URL, "created_at": optionalArtifactTime(createdAt),
			"updated_at": optionalArtifactTime(createdAt),
		}
		query, args, err := s.db.Dialect().Insert("assistant_artifacts").Prepared(true).
			Rows(record).OnConflict(goqu.DoUpdate("id", goqu.Record{
			"chat_id": goqu.I("excluded.chat_id"), "turn_sequence": goqu.I("excluded.turn_sequence"),
			"type": goqu.I("excluded.type"), "label": goqu.I("excluded.label"),
			"summary": goqu.I("excluded.summary"), "url": goqu.I("excluded.url"),
		})).ToSQL()
		if err != nil {
			return err
		}
		if _, err = s.db.Exec(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

func optionalArtifactTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.UTC()
}

// MarkIncidentInvestigation atomically marks an existing chat as containing an incident investigation.
func (s *ConversationHistoryRepository) MarkIncidentInvestigation(ctx context.Context, id string) error {
	query, args, err := s.db.Dialect().Update("assistant_chats").Prepared(true).
		Set(goqu.Record{"incident_investigation": true}).
		Where(goqu.Ex{"id": id, "incident_investigation": false}).ToSQL()
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, query, args...)
	return err
}

// UpdateTitle changes only the title of an existing chat and reports whether it exists.
func (s *ConversationHistoryRepository) UpdateTitle(ctx context.Context, id, title string) (bool, error) {
	query, args, err := s.db.Dialect().Update("assistant_chats").Prepared(true).
		Set(goqu.Record{"title": title}).Where(goqu.Ex{"id": id}).ToSQL()
	if err != nil {
		return false, err
	}
	result, err := s.db.Exec(ctx, query, args...)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return rows > 0, nil
}

// SaveTurns appends turns and usage atomically, creating metadata lazily.
// The creator is recorded only on the first insert.
func (s *ConversationHistoryRepository) SaveTurns(
	ctx context.Context,
	id string,
	options domain.SaveOptions,
	usage domain.TokenUsage,
	turns ...domain.Turn,
) (int, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return -1, fmt.Errorf("assistant conversation id is required")
	}
	if len(turns) == 0 && usage.IsZero() {
		return -1, nil
	}
	sequence := -1
	err := s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		chat, exists, err := s.ReadChatMetadata(ctx, id)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		if !exists {
			chat = domain.Chat{
				ID: id, Title: domain.DefaultChatTitle, CreatedAt: now, CreatedBy: options.CreatedBy,
				UpdatedAt: now, ReadOnly: options.ReadOnly,
			}
		}
		chat.AddUsage(usage)
		next := 0
		if exists && len(turns) > 0 {
			next, err = s.nextTurnSequence(ctx, id)
			if err != nil {
				return err
			}
		}
		chat.Title = domain.ResolveSavedChatTitle(chat.Title, options.Title, exists, next, turns)
		if len(turns) == 0 {
			return s.saveChatSummary(ctx, chat)
		}
		chat.UpdatedAt = now
		persistedTurns := turnsCreatedAt(turns, now)
		chat.Unread = chat.Unread || slices.ContainsFunc(persistedTurns, func(turn domain.Turn) bool {
			return turn.Role == "assistant"
		})
		chat.PrimaryArtifact = domain.SelectPrimaryArtifact(chat.PrimaryArtifact, persistedTurns)
		if err = s.saveChatSummary(ctx, chat); err != nil {
			return err
		}
		sequence = next + len(persistedTurns) - 1
		return s.insertTurns(ctx, id, next, persistedTurns)
	})
	return sequence, err
}

// Append appends turns without a usage sample.
func (s *ConversationHistoryRepository) Append(ctx context.Context, id string, turns ...domain.Turn) error {
	_, err := s.SaveTurns(ctx, id, domain.SaveOptions{}, domain.TokenUsage{}, turns...)
	return err
}

// Save atomically persists an entire chat, preserving timestamps during import.
func (s *ConversationHistoryRepository) Save(ctx context.Context, chat domain.Chat) error {
	return s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		chat.PrimaryArtifact = domain.SelectPrimaryArtifact(nil, chat.Turns)
		if err := s.saveChatSummary(ctx, chat); err != nil {
			return err
		}
		deleteQuery, deleteArgs, err := s.db.Dialect().Delete("assistant_turns").Prepared(true).
			Where(goqu.Ex{"chat_id": chat.ID}).ToSQL()
		if err != nil {
			return err
		}
		if _, err = s.db.Exec(ctx, deleteQuery, deleteArgs...); err != nil {
			return err
		}
		deleteQuery, deleteArgs, err = s.db.Dialect().Delete("assistant_artifacts").Prepared(true).
			Where(goqu.Ex{"chat_id": chat.ID, "logical_key": nil}).ToSQL()
		if err != nil {
			return err
		}
		if _, err = s.db.Exec(ctx, deleteQuery, deleteArgs...); err != nil {
			return err
		}
		resetQuery, resetArgs, err := s.db.Dialect().Update("assistant_artifacts").Prepared(true).
			Set(goqu.Record{"turn_sequence": nil}).
			Where(goqu.Ex{"chat_id": chat.ID}, goqu.I("logical_key").IsNotNull()).ToSQL()
		if err != nil {
			return err
		}
		if _, err = s.db.Exec(ctx, resetQuery, resetArgs...); err != nil {
			return err
		}
		return s.insertTurns(ctx, chat.ID, 0, chat.Turns)
	})
}

func (s *ConversationHistoryRepository) saveChatSummary(ctx context.Context, chat domain.Chat) error {
	if chat.CreatedAt.IsZero() || chat.UpdatedAt.IsZero() {
		return fmt.Errorf("assistant chat timestamps are required")
	}
	input, output, total := usageColumns(chat.Usage)
	var createdBy any
	if chat.CreatedBy != "" {
		createdBy = chat.CreatedBy
	}
	var primaryArtifact any
	if chat.PrimaryArtifact != nil {
		encoded, err := json.Marshal(chat.PrimaryArtifact)
		if err != nil {
			return err
		}
		primaryArtifact = string(encoded)
	}
	query, args, err := s.db.Dialect().Insert("assistant_chats").Prepared(true).
		Rows(goqu.Record{
			"id": chat.ID, "title": chat.Title, "created_at": chat.CreatedAt.UTC(), "created_by": createdBy,
			"updated_at": chat.UpdatedAt.UTC(), "input_tokens": input,
			"output_tokens": output, "total_tokens": total, "unread": chat.Unread,
			"primary_artifact": primaryArtifact, "read_only": chat.ReadOnly,
			"incident_investigation": chat.IncidentInvestigation,
		}).
		OnConflict(goqu.DoUpdate("id", goqu.Record{
			"title": goqu.I("excluded.title"), "created_at": goqu.I("excluded.created_at"),
			"updated_at": goqu.I("excluded.updated_at"), "input_tokens": goqu.I("excluded.input_tokens"),
			"output_tokens": goqu.I("excluded.output_tokens"), "total_tokens": goqu.I("excluded.total_tokens"),
			"unread":           goqu.I("excluded.unread"),
			"primary_artifact": goqu.I("excluded.primary_artifact"),
			"incident_investigation": goqu.Or(
				goqu.I("assistant_chats.incident_investigation"),
				goqu.I("excluded.incident_investigation"),
			),
		})).ToSQL()
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, query, args...)
	return err
}

func (s *ConversationHistoryRepository) nextTurnSequence(ctx context.Context, chatID string) (int, error) {
	query, args, err := s.db.Dialect().From("assistant_turns").Prepared(true).
		Select(goqu.COALESCE(goqu.MAX("sequence"), -1)).Where(goqu.Ex{"chat_id": chatID}).ToSQL()
	if err != nil {
		return 0, err
	}
	var last int
	if err = s.db.Get(ctx, &last, query, args...); err != nil {
		return 0, err
	}
	return last + 1, nil
}

func (s *ConversationHistoryRepository) insertTurns(
	ctx context.Context, chatID string, next int, turns []domain.Turn,
) error {
	for i, turn := range turns {
		if err := s.saveTurn(ctx, chatID, next+i, turn); err != nil {
			return err
		}
	}
	return nil
}

func turnsCreatedAt(turns []domain.Turn, createdAt time.Time) []domain.Turn {
	result := slices.Clone(turns)
	for i := range result {
		result[i].CreatedAt = createdAt
	}
	return result
}

func (s *ConversationHistoryRepository) saveTurn(
	ctx context.Context, chatID string, sequence int, turn domain.Turn,
) error {
	payload, err := json.Marshal(turn)
	if err != nil {
		return err
	}
	var createdAt any
	if !turn.CreatedAt.IsZero() {
		createdAt = turn.CreatedAt.UTC()
	}
	query, args, err := s.db.Dialect().Insert("assistant_turns").Prepared(true).
		Rows(goqu.Record{
			"chat_id": chatID, "sequence": sequence, "created_at": createdAt, "payload": string(payload),
		}).ToSQL()
	if err != nil {
		return err
	}
	if _, err = s.db.Exec(ctx, query, args...); err != nil {
		return err
	}
	return s.saveArtifacts(ctx, chatID, sequence, turn.CreatedAt, turn.Artifacts)
}

var chatColumns = []any{
	"id", "title", "created_at", "updated_at", "unread", "input_tokens", "output_tokens", "total_tokens",
	"primary_artifact", "read_only", "incident_investigation",
}

type chatRow struct {
	ID                    string         `db:"id"`
	Title                 string         `db:"title"`
	CreatedAt             time.Time      `db:"created_at"`
	CreatedBy             sql.NullString `db:"created_by"`
	UpdatedAt             time.Time      `db:"updated_at"`
	Unread                bool           `db:"unread"`
	ReadOnly              bool           `db:"read_only"`
	IncidentInvestigation bool           `db:"incident_investigation"`
	InputTokens           sql.NullInt64  `db:"input_tokens"`
	OutputTokens          sql.NullInt64  `db:"output_tokens"`
	TotalTokens           sql.NullInt64  `db:"total_tokens"`
	PrimaryArtifact       sql.NullString `db:"primary_artifact"`
}

type chatTurnRow struct {
	chatRow
	TurnSequence  sql.NullInt64 `db:"turn_sequence"`
	TurnCreatedAt sql.NullTime  `db:"turn_created_at"`
	TurnPayload   []byte        `db:"turn_payload"`
}

func (r chatRow) summary() (domain.ChatSummary, error) {
	result := domain.ChatSummary{
		ID: r.ID, Title: r.Title, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
		Unread: r.Unread, ReadOnly: r.ReadOnly, IncidentInvestigation: r.IncidentInvestigation,
	}
	if r.InputTokens.Valid || r.OutputTokens.Valid || r.TotalTokens.Valid {
		result.Usage = &domain.TokenUsage{
			InputTokens: r.InputTokens.Int64, OutputTokens: r.OutputTokens.Int64, TotalTokens: r.TotalTokens.Int64,
		}
	}
	if r.PrimaryArtifact.Valid {
		var artifact domain.Artifact
		if err := json.Unmarshal([]byte(r.PrimaryArtifact.String), &artifact); err != nil {
			return domain.ChatSummary{}, fmt.Errorf("decode assistant primary artifact: %w", err)
		}
		result.PrimaryArtifact = &artifact
	}
	return result, nil
}

func usageColumns(usage *domain.TokenUsage) (any, any, any) {
	if usage == nil {
		return nil, nil, nil
	}
	return usage.InputTokens, usage.OutputTokens, usage.TotalTokens
}
