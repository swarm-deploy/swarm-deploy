package artifact

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestSQLRepositoryListsAllTypesNewestFirstAndUndatedLast(t *testing.T) {
	db := testutil.OpenSQLite(t)
	createArtifactChat(t, db, "incident", "API investigation")
	createArtifactChat(t, db, "delivery", "Delivery changes")
	repository := NewSQLRepository(db)
	newest := time.Date(2026, 12, 2, 9, 10, 0, 0, time.UTC)
	older := newest.Add(-time.Hour)

	insertArtifact(t, db, artifactFixture{
		ID: "a-postmortem", ChatID: "incident", Type: "postmortem", Label: "API outage",
		Summary: "Requests failed", OccurredAt: &newest, CreatedAt: &newest, UpdatedAt: &newest, TurnSequence: intPointer(12),
	})
	insertArtifact(t, db, artifactFixture{
		ID: "b-pull-request", ChatID: "delivery", Type: "pull_request", Label: "PR #42",
		URL: "https://example.com/pull/42", CreatedAt: &newest, UpdatedAt: &newest,
	})
	insertArtifact(t, db, artifactFixture{
		ID: "c-branch", ChatID: "delivery", Type: "git_branch", Label: "fix/api", CreatedAt: &older,
	})
	insertArtifact(t, db, artifactFixture{
		ID: "d-future", ChatID: "delivery", Type: "future_type", Label: "Future artifact", UpdatedAt: &older,
	})
	insertArtifact(t, db, artifactFixture{
		ID: "e-legacy", ChatID: "incident", Type: "git_branch", Label: "legacy/branch",
	})

	page, err := repository.List(t.Context(), ListFilter{Limit: 20})
	require.NoError(t, err)
	require.Len(t, page.Artifacts, 5)
	assert.Equal(t, []string{
		"a-postmortem", "b-pull-request", "c-branch", "d-future", "e-legacy",
	}, artifactIDs(page.Artifacts))
	assert.Equal(t, "incident", page.Artifacts[0].SourceChatID)
	assert.Equal(t, "API investigation", page.Artifacts[0].SourceChatTitle)
	assert.Equal(t, intPointer(12), page.Artifacts[0].TurnSequence)
	assert.Equal(t, "future_type", page.Artifacts[3].Type)
	assert.Nil(t, page.Artifacts[4].OccurredAt)
	assert.Nil(t, page.Artifacts[4].CreatedAt)
	assert.Nil(t, page.Artifacts[4].UpdatedAt)
	assert.Empty(t, page.NextCursor)
}

func TestSQLRepositoryCursorPaginationIsStableAcrossDatedAndUndatedArtifacts(t *testing.T) {
	db := testutil.OpenSQLite(t)
	createArtifactChat(t, db, "chat", "Artifacts")
	repository := NewSQLRepository(db)
	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	for index, id := range []string{"a", "b", "c", "d", "e"} {
		fixture := artifactFixture{ID: id, ChatID: "chat", Type: "git_branch", Label: id}
		if index < 3 {
			fixture.CreatedAt = &at
		}
		insertArtifact(t, db, fixture)
	}

	first, err := repository.List(t.Context(), ListFilter{Limit: 2})
	require.NoError(t, err)
	require.NotEmpty(t, first.NextCursor)
	second, err := repository.List(t.Context(), ListFilter{Limit: 2, Cursor: first.NextCursor})
	require.NoError(t, err)
	require.NotEmpty(t, second.NextCursor)
	third, err := repository.List(t.Context(), ListFilter{Limit: 2, Cursor: second.NextCursor})
	require.NoError(t, err)
	assert.Empty(t, third.NextCursor)

	ids := append(artifactIDs(first.Artifacts), artifactIDs(second.Artifacts)...)
	ids = append(ids, artifactIDs(third.Artifacts)...)
	assert.Equal(t, []string{"a", "b", "c", "d", "e"}, ids)
	assert.Len(t, map[string]struct{}{"a": {}, "b": {}, "c": {}, "d": {}, "e": {}}, len(ids))
}

func TestSQLRepositoryLimitCursorAndEmptyBehavior(t *testing.T) {
	t.Run("hard maximum falls back to default", func(t *testing.T) {
		db := testutil.OpenSQLite(t)
		createArtifactChat(t, db, "chat", "Artifacts")
		at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
		for index := 0; index < 25; index++ {
			id := fmt.Sprintf("artifact-%02d", index)
			insertArtifact(t, db, artifactFixture{
				ID: id, ChatID: "chat", Type: "git_branch", Label: id, CreatedAt: &at,
			})
		}
		page, err := NewSQLRepository(db).List(t.Context(), ListFilter{Limit: maxListLimit + 1})
		require.NoError(t, err)
		assert.Len(t, page.Artifacts, defaultListLimit)
		assert.NotEmpty(t, page.NextCursor)
	})

	t.Run("invalid cursor", func(t *testing.T) {
		db := testutil.OpenSQLite(t)
		_, err := NewSQLRepository(db).List(t.Context(), ListFilter{Cursor: "not-a-cursor"})
		assert.ErrorIs(t, err, ErrInvalidCursor)
	})

	t.Run("empty list", func(t *testing.T) {
		page, err := NewSQLRepository(testutil.OpenSQLite(t)).List(t.Context(), ListFilter{})
		require.NoError(t, err)
		assert.Empty(t, page.Artifacts)
		assert.Empty(t, page.NextCursor)
	})
}

type artifactFixture struct {
	ID           string
	ChatID       string
	Type         string
	Label        string
	Summary      string
	URL          string
	TurnSequence *int
	OccurredAt   *time.Time
	CreatedAt    *time.Time
	UpdatedAt    *time.Time
}

func createArtifactChat(t *testing.T, db storage.Database, id, title string) {
	t.Helper()
	history := conversation.NewSQLHistoryStorage(db)
	_, err := history.SaveTurns(t.Context(), id, conversation.SaveOptions{}, conversation.TokenUsage{},
		conversation.Turn{Role: "user", Content: title})
	require.NoError(t, err)
	_, err = history.UpdateTitle(t.Context(), id, title)
	require.NoError(t, err)
}

func insertArtifact(t *testing.T, db storage.Database, fixture artifactFixture) {
	t.Helper()
	_, err := db.Exec(t.Context(), `INSERT INTO assistant_artifacts (
		id, chat_id, turn_sequence, type, label, summary, search_text, url, payload, occurred_at, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, '{}', ?, ?, ?)`,
		fixture.ID, fixture.ChatID, fixture.TurnSequence, fixture.Type, fixture.Label, fixture.Summary,
		"private search text", fixture.URL, fixture.OccurredAt, fixture.CreatedAt, fixture.UpdatedAt)
	require.NoError(t, err)
}

func artifactIDs(items []Item) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

func intPointer(value int) *int { return &value }
