package repository

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	sqlitemigrations "github.com/swarm-deploy/swarm-deploy/migrations/sqlite"
)

func TestSQLChatUsageDistinguishesMissingAndZero(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)
	now := time.Date(2026, 4, 5, 6, 7, 8, 9, time.UTC)

	require.NoError(t, repo.Save(t.Context(), domain.Chat{
		ID: "missing", Title: "Missing", CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, repo.Save(t.Context(), domain.Chat{
		ID: "zero", Title: "Zero", CreatedAt: now, UpdatedAt: now, Usage: &domain.TokenUsage{},
	}))

	missing, exists, err := repo.ReadChat(t.Context(), "missing")
	require.NoError(t, err)
	require.True(t, exists)
	assert.Nil(t, missing.Usage)
	zero, exists, err := repo.ReadChat(t.Context(), "zero")
	require.NoError(t, err)
	require.True(t, exists)
	assert.Equal(t, &domain.TokenUsage{}, zero.Usage)

	var rows []struct {
		ID    string        `db:"id"`
		Input sql.NullInt64 `db:"input_tokens"`
	}
	require.NoError(t, db.Select(t.Context(), &rows,
		"SELECT id,input_tokens FROM assistant_chats ORDER BY id"))
	require.Len(t, rows, 2)
	assert.False(t, rows[0].Input.Valid)
	assert.True(t, rows[1].Input.Valid)
	assert.Zero(t, rows[1].Input.Int64)
}

func TestSQLChatTransactionsAndRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := storage.OpenSQLite(ctx, dir)
	require.NoError(t, err)
	repo := NewConversationHistoryRepository(db)
	for _, id := range []string{"", "  "} {
		_, err = repo.SaveTurns(ctx, id, domain.SaveOptions{}, domain.TokenUsage{}, domain.Turn{Role: "user", Content: "hello"})
		require.Error(t, err)
	}
	_, exists, err := repo.ReadChat(ctx, "missing")
	require.NoError(t, err)
	assert.False(t, exists)
	_, err = repo.SaveTurns(ctx, "chat", domain.SaveOptions{}, domain.TokenUsage{InputTokens: 2, TotalTokens: 2}, domain.Turn{Role: "user", Content: "Hello"})
	require.NoError(t, err)
	require.ErrorIs(t, db.WithinTransaction(ctx, func(ctx context.Context) error {
		_, err = repo.SaveTurns(ctx, "chat", domain.SaveOptions{}, domain.TokenUsage{OutputTokens: 5, TotalTokens: 5}, domain.Turn{Role: "assistant", Content: "rollback"})
		require.NoError(t, err)
		return assert.AnError
	}), assert.AnError)
	require.NoError(t, db.Close())
	db, err = storage.OpenSQLite(ctx, dir)
	require.NoError(t, err)
	defer db.Close()
	repo = NewConversationHistoryRepository(db)
	chat, exists, err := repo.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, exists)
	require.Len(t, chat.Turns, 1)
	assert.EqualValues(t, 2, chat.Usage.TotalTokens)
	summaries, err := repo.ReadChats(ctx)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, chat.Title, summaries[0].Title)
	// Failure after metadata was updated must also restore metadata and original turns.
	_, err = db.Exec(ctx, "CREATE TRIGGER reject_turn BEFORE INSERT ON assistant_turns BEGIN SELECT RAISE(ABORT, 'injected turn failure'); END")
	require.NoError(t, err)
	_, err = repo.SaveTurns(ctx, "chat", domain.SaveOptions{}, domain.TokenUsage{TotalTokens: 100}, domain.Turn{Role: "assistant", Content: "lost"})
	require.Error(t, err)
	unchanged, exists, err := repo.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, exists)
	assert.Equal(t, chat, unchanged)
}

func TestSQLChatPersistsTurnCreatedAt(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)
	before := time.Now().UTC()

	_, err = repo.SaveTurns(ctx, "chat", domain.SaveOptions{}, domain.TokenUsage{}, domain.Turn{Role: "user", Content: "Hello"})
	require.NoError(t, err)
	after := time.Now().UTC()

	chat, found, err := repo.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, chat.Turns, 1)
	assert.False(t, chat.Turns[0].CreatedAt.Before(before))
	assert.False(t, chat.Turns[0].CreatedAt.After(after))

	var stored sql.NullTime
	require.NoError(t, db.Get(ctx, &stored,
		"SELECT created_at FROM assistant_turns WHERE chat_id = ? AND sequence = ?", "chat", 0))
	require.True(t, stored.Valid)
	assert.Equal(t, chat.Turns[0].CreatedAt, stored.Time.UTC())
}

func TestSQLReadOnlyChatKeepsModeWhenAppendingTurns(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)

	_, err = repo.SaveTurns(ctx, "chat", domain.SaveOptions{CreatedBy: "mcp", ReadOnly: true}, domain.TokenUsage{},
		domain.Turn{Role: "user", Content: "Check the cluster"})
	require.NoError(t, err)
	_, err = repo.SaveTurns(ctx, "chat", domain.SaveOptions{}, domain.TokenUsage{},
		domain.Turn{Role: "assistant", Content: "The cluster is healthy"})
	require.NoError(t, err)
	_, err = repo.SaveTurns(ctx, "chat", domain.SaveOptions{}, domain.TokenUsage{},
		domain.Turn{Role: "user", Content: "Restart api"})
	require.NoError(t, err)

	chat, found, err := repo.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, chat.ReadOnly)
	assert.Equal(t, "mcp", chat.CreatedBy)
	require.Len(t, chat.Turns, 3)

	summaries, err := repo.ReadChats(ctx)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.True(t, summaries[0].ReadOnly)
}

func TestSQLMarkIncidentInvestigationIsMonotonic(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)

	_, err = repo.SaveTurns(ctx, "chat", domain.SaveOptions{CreatedBy: "alice", ReadOnly: true},
		domain.TokenUsage{InputTokens: 7, TotalTokens: 7}, domain.Turn{Role: "user", Content: "Investigate api"})
	require.NoError(t, err)
	before, found, err := repo.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	assert.False(t, before.IncidentInvestigation)

	require.NoError(t, repo.MarkIncidentInvestigation(ctx, "chat"))
	require.NoError(t, repo.MarkIncidentInvestigation(ctx, "chat"), "repeated marking must be idempotent")
	require.NoError(t, repo.MarkIncidentInvestigation(ctx, "missing"))

	metadata, found, err := repo.ReadChatMetadata(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, metadata.IncidentInvestigation)
	assert.Equal(t, before.UpdatedAt, metadata.UpdatedAt)
	assert.Equal(t, before.Title, metadata.Title)
	assert.Equal(t, before.Unread, metadata.Unread)
	assert.Equal(t, before.ReadOnly, metadata.ReadOnly)
	assert.Equal(t, before.Usage, metadata.Usage)
	assert.Equal(t, before.PrimaryArtifact, metadata.PrimaryArtifact)

	_, err = repo.SaveTurns(ctx, "chat", domain.SaveOptions{}, domain.TokenUsage{},
		domain.Turn{Role: "assistant", Content: "The service is healthy"})
	require.NoError(t, err)
	chat, found, err := repo.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, chat.IncidentInvestigation, "saving messages must not clear the marker")

	summaries, err := repo.ReadChats(ctx)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.True(t, summaries[0].IncidentInvestigation)
}

func TestSQLChatInitialTitle(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)

	for _, tc := range []struct {
		name  string
		title string
		want  string
	}{
		{name: "automatic", want: "First message"},
		{name: "explicit", title: "Telegram: API incident", want: "Telegram: API incident"},
		{name: "default literal", title: "New chat", want: "New chat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := repo.SaveTurns(t.Context(), tc.name, domain.SaveOptions{Title: tc.title}, domain.TokenUsage{},
				domain.Turn{Role: "user", Content: "First message"})
			require.NoError(t, err)
			chat, found, err := repo.ReadChat(t.Context(), tc.name)
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, tc.want, chat.Title)

			_, err = repo.SaveTurns(t.Context(), tc.name, domain.SaveOptions{Title: "Different title"}, domain.TokenUsage{},
				domain.Turn{Role: "user", Content: "Follow-up message"})
			require.NoError(t, err)
			chat, found, err = repo.ReadChat(t.Context(), tc.name)
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, tc.want, chat.Title)
		})
	}
}

func TestSQLUpdateChatTitleChangesOnlyTitle(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)
	artifact := domain.Artifact{Type: domain.ArtifactTypePullRequest, Label: "PR #42", URL: "https://example.com/pull/42"}

	_, err = repo.SaveTurns(ctx, "chat", domain.SaveOptions{CreatedBy: "alice", ReadOnly: true},
		domain.TokenUsage{InputTokens: 7, OutputTokens: 3, TotalTokens: 10},
		domain.Turn{Role: "user", Content: "Original title"},
		domain.Turn{Role: "assistant", Content: "Reply", Artifacts: []domain.Artifact{artifact}})
	require.NoError(t, err)
	before, found, err := repo.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	recentAt := before.UpdatedAt.Add(time.Hour)
	require.NoError(t, repo.Save(ctx, domain.Chat{
		ID: "recent", Title: "Recent chat", CreatedAt: recentAt, UpdatedAt: recentAt,
	}))
	beforeRename, err := repo.ReadChats(ctx)
	require.NoError(t, err)
	require.Len(t, beforeRename, 2)
	assert.Equal(t, []string{"recent", "chat"}, []string{beforeRename[0].ID, beforeRename[1].ID})

	found, err = repo.UpdateTitle(ctx, "chat", "Renamed chat")
	require.NoError(t, err)
	require.True(t, found)
	after, found, err := repo.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	want := before
	want.Title = "Renamed chat"
	assert.Equal(t, want, after)
	assert.Equal(t, before.UpdatedAt, after.UpdatedAt)

	summaries, err := repo.ReadChats(ctx)
	require.NoError(t, err)
	require.Len(t, summaries, 2)
	assert.Equal(t, []string{"recent", "chat"}, []string{summaries[0].ID, summaries[1].ID})
	assert.Equal(t, "Renamed chat", summaries[1].Title)
	assert.Equal(t, before.UpdatedAt, summaries[1].UpdatedAt)
	assert.Equal(t, before.Unread, summaries[1].Unread)
	assert.Equal(t, before.ReadOnly, summaries[1].ReadOnly)
	assert.Equal(t, before.Usage, summaries[1].Usage)
	assert.Equal(t, before.PrimaryArtifact, summaries[1].PrimaryArtifact)

	found, err = repo.UpdateTitle(ctx, "missing", "New title")
	require.NoError(t, err)
	assert.False(t, found)
}

func TestSQLChatAppendsAfterLastSequenceWithoutReplacingHistory(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)
	require.NoError(t, repo.Append(ctx, "chat", domain.Turn{Role: "user", Content: "Original title"}))
	_, err = db.Exec(ctx, "UPDATE assistant_turns SET sequence = 5 WHERE chat_id = 'chat'")
	require.NoError(t, err)
	_, err = db.Exec(ctx, "CREATE TRIGGER keep_history BEFORE DELETE ON assistant_turns BEGIN SELECT RAISE(ABORT, 'unexpected delete'); END")
	require.NoError(t, err)

	_, err = repo.SaveTurns(ctx, "chat", domain.SaveOptions{}, domain.TokenUsage{TotalTokens: 2},
		domain.Turn{Role: "assistant", Content: "First reply"}, domain.Turn{Role: "user", Content: "Follow-up"})
	require.NoError(t, err)
	var sequences []int
	require.NoError(t, db.Select(ctx, &sequences, "SELECT sequence FROM assistant_turns WHERE chat_id = ? ORDER BY sequence", "chat"))
	assert.Equal(t, []int{5, 6, 7}, sequences)
	chat, found, err := repo.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "Original title", chat.Title)
	assert.Equal(t, &domain.TokenUsage{TotalTokens: 2}, chat.Usage)
}

func TestSQLChatConcurrentAppends(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	repo := NewConversationHistoryRepository(db)
	var group sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		group.Go(func() {
			_, err := repo.SaveTurns(ctx, "chat", domain.SaveOptions{}, domain.TokenUsage{TotalTokens: 1}, domain.Turn{Role: "user", Content: "hello"})
			errs <- err
		})
	}
	group.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	chat, exists, err := repo.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, exists)
	assert.Len(t, chat.Turns, 8)
	assert.EqualValues(t, 8, chat.Usage.TotalTokens)
}

func TestSQLChatReadDoesNotWaitForWriter(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)
	require.NoError(t, repo.Append(ctx, "chat", domain.Turn{Role: "user", Content: "Original"}))

	writerStarted := make(chan struct{})
	releaseWriter := make(chan struct{})
	writerDone := make(chan error, 1)
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseWriter) }) }
	defer release()
	go func() {
		writerDone <- db.WithinTransaction(ctx, func(ctx context.Context) error {
			_, updateErr := db.Exec(ctx, "UPDATE assistant_chats SET title = ? WHERE id = ?", "Pending", "chat")
			if updateErr != nil {
				return updateErr
			}
			close(writerStarted)
			<-releaseWriter
			return assert.AnError
		})
	}()
	select {
	case <-writerStarted:
	case writerErr := <-writerDone:
		require.NoError(t, writerErr)
	case <-time.After(time.Second):
		require.Fail(t, "writer did not start")
	}

	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	chat, found, err := repo.ReadChat(readCtx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "Original", chat.Title)
	require.Len(t, chat.Turns, 1)
	assert.Equal(t, 0, chat.Turns[0].Sequence)
	assert.False(t, chat.Turns[0].CreatedAt.IsZero())
	assert.Equal(t, "user", chat.Turns[0].Role)
	assert.Equal(t, "Original", chat.Turns[0].Content)

	release()
	require.ErrorIs(t, <-writerDone, assert.AnError)
}

func TestSQLChatPrimaryArtifactSelection(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)

	branchA := domain.Artifact{Type: domain.ArtifactTypeGitBranch, Label: "branch-a", URL: "https://example.com/branch-a"}
	pullRequest42 := domain.Artifact{Type: domain.ArtifactTypePullRequest, Label: "PR #42", URL: "https://example.com/pull/42"}
	branchB := domain.Artifact{Type: domain.ArtifactTypeGitBranch, Label: "branch-b"}
	pullRequest43 := domain.Artifact{Type: domain.ArtifactTypePullRequest, Label: "PR #43", URL: "https://example.com/pull/43"}

	steps := []struct {
		name string
		turn domain.Turn
		want domain.Artifact
	}{
		{name: "branch A", turn: domain.Turn{Role: "assistant", Content: "A", Artifacts: []domain.Artifact{branchA}}, want: branchA},
		{name: "PR 42", turn: domain.Turn{Role: "assistant", Content: "PR", Artifacts: []domain.Artifact{pullRequest42}}, want: pullRequest42},
		{name: "ordinary reply", turn: domain.Turn{Role: "assistant", Content: "No artifact"}, want: pullRequest42},
		{name: "branch B", turn: domain.Turn{Role: "assistant", Content: "B", Artifacts: []domain.Artifact{branchB}}, want: pullRequest42},
		{name: "PR 43", turn: domain.Turn{Role: "assistant", Content: "New PR", Artifacts: []domain.Artifact{pullRequest43}}, want: pullRequest43},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			require.NoError(t, repo.Append(ctx, "chat", step.turn))
			summaries, readErr := repo.ReadChats(ctx)
			require.NoError(t, readErr)
			require.Len(t, summaries, 1)
			assert.Equal(t, &step.want, summaries[0].PrimaryArtifact)
		})
	}

	chat, found, err := repo.ReadChat(ctx, "chat")
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, chat.Turns, len(steps))
	assert.Equal(t, []domain.Artifact{branchA}, chat.Turns[0].Artifacts)
	assert.Equal(t, &pullRequest43, chat.PrimaryArtifact)

	var stored []struct {
		ID           string `db:"id"`
		Type         string `db:"type"`
		Label        string `db:"label"`
		TurnSequence int    `db:"turn_sequence"`
	}
	require.NoError(t, db.Select(ctx, &stored,
		"SELECT id, type, label, turn_sequence FROM assistant_artifacts WHERE chat_id = ? ORDER BY turn_sequence",
		"chat",
	))
	require.Len(t, stored, 4)
	for _, artifact := range stored {
		assert.NotEmpty(t, artifact.ID)
	}
	assert.Equal(t, []string{"branch-a", "PR #42", "branch-b", "PR #43"}, []string{
		stored[0].Label, stored[1].Label, stored[2].Label, stored[3].Label,
	})
	assert.Equal(t, []int{0, 1, 3, 4}, []int{
		stored[0].TurnSequence, stored[1].TurnSequence, stored[2].TurnSequence, stored[3].TurnSequence,
	})
}

func TestSQLChatFullSaveRebuildsPrimaryArtifact(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)
	now := time.Now().UTC()
	pullRequest := domain.Artifact{Type: domain.ArtifactTypePullRequest, Label: "PR #42", URL: "https://example.com/pull/42"}

	require.NoError(t, repo.Save(ctx, domain.Chat{
		ID: "chat", Title: "Artifacts", CreatedAt: now, UpdatedAt: now,
		PrimaryArtifact: &domain.Artifact{Type: domain.ArtifactTypeGitBranch, Label: "stale"},
		Turns: []domain.Turn{
			{Role: "assistant", Content: "Branch", Artifacts: []domain.Artifact{{Type: domain.ArtifactTypeGitBranch, Label: "branch"}}},
			{Role: "assistant", Content: "PR", Artifacts: []domain.Artifact{pullRequest}},
			{Role: "assistant", Content: "Later branch", Artifacts: []domain.Artifact{{Type: domain.ArtifactTypeGitBranch, Label: "later"}}},
		},
	}))

	summaries, err := repo.ReadChats(ctx)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, &pullRequest, summaries[0].PrimaryArtifact)
}

func TestSQLChatPreservesCreatorFromFirstInsert(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)

	for _, tc := range []struct {
		id        string
		createdBy string
		want      sql.NullString
	}{
		{id: "authenticated", createdBy: "alice", want: sql.NullString{String: "alice", Valid: true}},
		{id: "anonymous"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			_, err = repo.SaveTurns(ctx, tc.id, domain.SaveOptions{CreatedBy: tc.createdBy}, domain.TokenUsage{InputTokens: 1, TotalTokens: 1})
			require.NoError(t, err)
			_, err = repo.SaveTurns(ctx, tc.id, domain.SaveOptions{CreatedBy: "bob"}, domain.TokenUsage{}, domain.Turn{Role: "user", Content: "hello"})
			require.NoError(t, err)

			var createdBy sql.NullString
			require.NoError(t, db.Get(ctx, &createdBy, "SELECT created_by FROM assistant_chats WHERE id = ?", tc.id))
			assert.Equal(t, tc.want, createdBy)
		})
	}
}

func TestSQLAssistantUsageCalendarBuckets(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)

	date := func(value string) time.Time {
		parsed, err := time.Parse(time.DateOnly, value)
		require.NoError(t, err)
		return parsed
	}
	for i, sample := range []struct {
		createdAt time.Time
		usage     *domain.TokenUsage
	}{
		{date("2026-11-01"), &domain.TokenUsage{InputTokens: 100}},
		{date("2026-11-02"), nil},
		{date("2026-11-15").Add(23 * time.Hour).In(time.FixedZone("offset", 3*60*60)), &domain.TokenUsage{2, 1, 4}},
		{date("2026-11-15"), &domain.TokenUsage{3, 1, 4}},
		{date("2026-11-17"), &domain.TokenUsage{9, 3, 13}},
		{date("2026-12-02"), &domain.TokenUsage{8, 2, 10}},
		{date("2026-12-03"), &domain.TokenUsage{OutputTokens: 100}},
	} {
		require.NoError(t, repo.Save(ctx, domain.Chat{
			ID: strconv.Itoa(i), Title: "domain.Chat", CreatedAt: sample.createdAt,
			UpdatedAt: date("2026-12-04"), Usage: sample.usage,
		}))
	}

	for _, tc := range []struct {
		name     string
		interval domain.UsageInterval
		from, to string
		want     []domain.UsageBucket
	}{
		{"daily", domain.UsageDaily, "2026-11-15", "2026-11-18", []domain.UsageBucket{
			{date("2026-11-15"), domain.TokenUsage{5, 2, 8}},
			{date("2026-11-16"), domain.TokenUsage{}},
			{date("2026-11-17"), domain.TokenUsage{9, 3, 13}},
		}},
		{"weekly", domain.UsageWeekly, "2026-11-15", "2026-12-03", []domain.UsageBucket{
			{date("2026-11-09"), domain.TokenUsage{5, 2, 8}},
			{date("2026-11-16"), domain.TokenUsage{9, 3, 13}},
			{date("2026-11-23"), domain.TokenUsage{}},
			{date("2026-11-30"), domain.TokenUsage{8, 2, 10}},
		}},
		{"monthly", domain.UsageMonthly, "2026-11-15", "2026-12-03", []domain.UsageBucket{
			{date("2026-11-01"), domain.TokenUsage{14, 5, 21}},
			{date("2026-12-01"), domain.TokenUsage{8, 2, 10}},
		}},
		{"only chats without usage", domain.UsageWeekly, "2026-11-02", "2026-11-15", []domain.UsageBucket{}},
		{"only chat update dates in range", domain.UsageDaily, "2026-12-04", "2026-12-05", []domain.UsageBucket{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := repo.ReadUsage(t.Context(), date(tc.from), date(tc.to), tc.interval)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestSQLChatUnread(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenSQLite(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)

	for _, step := range []struct {
		name string
		role string
		mark *int
		want bool
	}{
		{name: "first question", role: "user"},
		{name: "first reply", role: "assistant", want: true},
		{name: "later question preserves unread", role: "user", want: true},
		{name: "user sequence cannot clear unread", mark: new(2), want: true},
		{name: "mark latest assistant reply even after a newer question", mark: new(1)},
		{name: "repeat acknowledgement", mark: new(1)},
		{name: "second reply", role: "assistant", want: true},
		{name: "delayed acknowledgement", mark: new(1), want: true},
		{name: "future sequence cannot clear unread", mark: new(4), want: true},
		{name: "mark second reply", mark: new(3)},
		{name: "later question preserves read", role: "user"},
	} {
		t.Run(step.name, func(t *testing.T) {
			if step.mark == nil {
				require.NoError(t, repo.Append(ctx, "chat", domain.Turn{Role: step.role, Content: step.name}))
			} else {
				before, found, err := repo.ReadChat(ctx, "chat")
				require.NoError(t, err)
				require.True(t, found)
				require.NoError(t, repo.MarkRead(ctx, "chat", *step.mark))
				after, found, err := repo.ReadChat(ctx, "chat")
				require.NoError(t, err)
				require.True(t, found)
				assert.Equal(t, before.UpdatedAt, after.UpdatedAt)
				assert.Equal(t, before.Turns, after.Turns)
			}
			chats, err := repo.ReadChats(ctx)
			require.NoError(t, err)
			require.Len(t, chats, 1)
			assert.Equal(t, step.want, chats[0].Unread)
		})
	}
}

func TestSQLChatUnreadMigration(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	legacy, err := sql.Open("sqlite", filepath.Join(dir, "swarm-deploy.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = legacy.Close() })
	migrations, err := goose.NewProvider(goose.DialectSQLite3, legacy, sqlitemigrations.Files)
	require.NoError(t, err)
	_, err = migrations.UpTo(ctx, 8)
	require.NoError(t, err)
	now := time.Now().UnixNano()
	_, err = legacy.ExecContext(ctx, "INSERT INTO assistant_chats (id, title, created_at, updated_at) VALUES ('old', 'Old', ?, ?)", now, now)
	require.NoError(t, err)
	_, err = legacy.ExecContext(ctx, `INSERT INTO assistant_turns (chat_id, sequence, payload) VALUES ('old', 7, '{"role":"assistant","content":"Existing reply"}')`)
	require.NoError(t, err)
	require.NoError(t, legacy.Close())

	db, err := storage.OpenSQLite(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	chat, found, err := NewConversationHistoryRepository(db).ReadChat(ctx, "old")
	require.NoError(t, err)
	require.True(t, found)
	assert.False(t, chat.Unread)
	require.Len(t, chat.Turns, 1)
	assert.Equal(t, 7, chat.Turns[0].Sequence)
	assert.True(t, chat.Turns[0].CreatedAt.IsZero())
	assert.Equal(t, "Existing reply", chat.Turns[0].Content)
	assert.Empty(t, chat.Turns[0].Artifacts)
	assert.Nil(t, chat.PrimaryArtifact)
	var createdAt sql.NullInt64
	require.NoError(t, db.Get(ctx, &createdAt,
		"SELECT created_at FROM assistant_turns WHERE chat_id = ? AND sequence = ?", "old", 7))
	assert.False(t, createdAt.Valid)
}

func TestSQLIncidentInvestigationMigrationDefaultsExistingChatsToFalse(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	legacy, err := sql.Open("sqlite", filepath.Join(dir, "swarm-deploy.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = legacy.Close() })
	migrations, err := goose.NewProvider(goose.DialectSQLite3, legacy, sqlitemigrations.Files)
	require.NoError(t, err)
	_, err = migrations.UpTo(ctx, 15)
	require.NoError(t, err)
	now := time.Now().UnixNano()
	_, err = legacy.ExecContext(ctx,
		"INSERT INTO assistant_chats (id, title, created_at, updated_at) VALUES ('old', 'Old', ?, ?)", now, now)
	require.NoError(t, err)
	require.NoError(t, legacy.Close())

	db, err := storage.OpenSQLite(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := NewConversationHistoryRepository(db)
	chat, found, err := repo.ReadChat(ctx, "old")
	require.NoError(t, err)
	require.True(t, found)
	assert.False(t, chat.IncidentInvestigation)
	summaries, err := repo.ReadChats(ctx)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.False(t, summaries[0].IncidentInvestigation)
}

func TestSplitAssistantDatabasePersistsChatAndArtifacts(t *testing.T) {
	dir := t.TempDir()
	databases, err := storage.OpenSQLiteDatabases(t.Context(), filepath.Join(dir, "default.sqlite"), filepath.Join(dir, "assistant.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, databases.Close()) })

	history := NewConversationHistoryRepository(databases.Assistant)
	_, err = history.SaveTurns(t.Context(), "split-chat", domain.SaveOptions{}, domain.TokenUsage{}, domain.Turn{Role: "user", Content: "Investigate"})
	require.NoError(t, err)
	require.NoError(t, history.MarkIncidentInvestigation(t.Context(), "split-chat"))
	chat, found, err := history.ReadChat(t.Context(), "split-chat")
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, chat.IncidentInvestigation)
	require.Len(t, chat.Turns, 1)
	require.False(t, chat.Turns[0].CreatedAt.IsZero())

	repo := NewPostmortemRepository(databases.Assistant)
	postmortem := domain.Postmortem{ID: "split-artifact", SourceChatID: "split-chat", Title: "Investigation", Resources: []domain.Resource{{Stack: "prod", Service: "api"}}, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	upsertPostmortem(t, databases.Assistant, repo, postmortem)
	loaded, found, err := repo.Get(t.Context(), "split-artifact")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, postmortem.Resources, loaded.Resources)
	embeddings := NewEmbeddingRepository(databases.Assistant)
	err = embeddings.Replace(t.Context(), []domain.Embedding{{
		Stack: "prod", Service: "api", EmbeddingModel: "model", EndpointHash: "endpoint",
		DocumentVersion: 1, DocumentHash: "hash", Dimensions: 2, Vector: []float64{1, 0}, UpdatedAt: time.Now().UTC(),
	}})
	require.NoError(t, err)
	for _, table := range []string{"assistant_chats", "assistant_artifacts", "assistant_artifact_resources", "assistant_rag_embeddings"} {
		var defaultCount, assistantCount int
		require.NoError(t, databases.Default.Get(t.Context(), &defaultCount, "SELECT COUNT(*) FROM "+table))
		require.NoError(t, databases.Assistant.Get(t.Context(), &assistantCount, "SELECT COUNT(*) FROM "+table))
		assert.Zero(t, defaultCount, table)
		assert.Equal(t, 1, assistantCount, table)
	}
}
