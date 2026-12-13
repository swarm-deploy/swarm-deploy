package tools

import (
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestArtifactSearchReturnsCompactArtifactsWithoutRawChatHistory(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	_, err := history.SaveTurns(t.Context(), "delivery", assistantdomain.SaveOptions{}, assistantdomain.TokenUsage{},
		assistantdomain.Turn{Role: "user", Content: "secret raw chat phrase"},
		assistantdomain.Turn{Role: "assistant", Content: "Created", Artifacts: []assistantdomain.Artifact{{
			Type: assistantdomain.ArtifactTypePullRequest, Label: "PR #42", Summary: "Pause Sync support",
			URL: "https://example.com/pull/42",
		}}},
	)
	require.NoError(t, err)
	_, err = history.UpdateTitle(t.Context(), "delivery", "Pause Sync delivery")
	require.NoError(t, err)

	response, err := NewArtifactSearch(assistantrepository.NewArtifactRepository(db)).Execute(t.Context(), routing.Request{
		Payload: artifactSearchRequest{Query: "pause sync", Types: []string{"pull_request"}, Limit: artifactIntPointer(5)},
	})
	require.NoError(t, err)
	encoded, err := json.Marshal(response.Payload)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"label":"PR #42"`)
	assert.Contains(t, string(encoded), `"source_chat_title":"Pause Sync delivery"`)
	assert.NotContains(t, string(encoded), "secret raw chat phrase")
	assert.NotContains(t, string(encoded), "messages")
}

func TestArtifactSearchRejectsInvalidBounds(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	testCases := []struct {
		name    string
		request artifactSearchRequest
		error   string
	}{
		{name: "limit too small", request: artifactSearchRequest{Limit: artifactIntPointer(0)}, error: "limit must be between 1 and 50"},
		{name: "limit too large", request: artifactSearchRequest{Limit: artifactIntPointer(51)}, error: "limit must be between 1 and 50"},
		{name: "empty time range", request: artifactSearchRequest{From: &now, To: &now}, error: "from must be before to"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := NewArtifactSearch(nil).Execute(t.Context(), routing.Request{Payload: testCase.request})
			assert.EqualError(t, err, testCase.error)
		})
	}
}

func artifactIntPointer(value int) *int { return &value }
