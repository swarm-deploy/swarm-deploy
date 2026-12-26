package tools

import (
	"context"
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
)

func TestListGitCommitsExecute(t *testing.T) {
	repository := &fakeGitRepository{
		commits: []gitx.CommitMeta{
			{
				Hash:        "abc123",
				Message:     "first",
				Author:      "alice",
				AuthorEmail: "alice@example.com",
				Time:        time.Date(2026, time.March, 27, 10, 0, 0, 0, time.UTC),
			},
			{
				Hash:        "def456",
				Message:     "second",
				Author:      "bob",
				AuthorEmail: "bob@example.com",
				Time:        time.Date(2026, time.March, 27, 11, 0, 0, 0, time.UTC),
			},
		},
	}

	response, err := NewListGitCommits(repository).Execute(context.Background(), routing.Request{
		Payload: listGitCommitsRequest{
			Limit: intPointer(2),
		},
	})
	require.NoError(t, err, "execute git_commit_list")

	assert.Equal(t, 1, repository.listCalled, "repository list should be called once")
	assert.Equal(t, 2, repository.listLimit, "unexpected repository list limit")

	var payload struct {
		Commits []gitCommitPayload `json:"commits"`
	}

	encoded, err := json.Marshal(response.Payload)
	require.NoError(t, err, "encode response payload")
	require.NoError(t, json.Unmarshal(encoded, &payload), "decode response payload")
	require.Len(t, payload.Commits, 2, "unexpected commits count")
	assert.Equal(t, "abc123", payload.Commits[0].Hash, "unexpected first commit hash")
	assert.Equal(t, "second", payload.Commits[1].Message, "unexpected second commit message")
	assert.Equal(t, "2026-03-27T11:00:00Z", payload.Commits[1].Time, "unexpected second commit time")
}

func TestListGitCommitsExecuteLimits(t *testing.T) {
	for _, tt := range []struct {
		name      string
		limit     *int
		wantLimit int
	}{
		{name: "default", wantLimit: 10},
		{name: "above maximum", limit: intPointer(101), wantLimit: 100},
		{name: "zero", limit: intPointer(0)},
		{name: "negative", limit: intPointer(-1)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repository := &fakeGitRepository{}
			_, err := NewListGitCommits(repository).Execute(t.Context(), routing.Request{
				Payload: listGitCommitsRequest{Limit: tt.limit},
			})
			if tt.wantLimit == 0 {
				require.ErrorContains(t, err, "limit must be > 0")
				assert.Zero(t, repository.listCalled)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 1, repository.listCalled)
			assert.Equal(t, tt.wantLimit, repository.listLimit)
		})
	}
}

func intPointer(value int) *int {
	return &value
}
