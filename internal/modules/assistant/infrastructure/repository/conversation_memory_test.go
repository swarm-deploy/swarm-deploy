package repository

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

func TestInMemoryConversationStorageReplaceAndGet(t *testing.T) {
	storage := NewInMemoryConversationStorage(time.Minute, 3)

	storage.Replace("conv-1", false, []domain.Turn{{Role: "user", Content: "old"}})
	turns := []domain.Turn{{Role: "user", Content: "hello"}}
	storage.Replace("conv-1", true, turns)
	turns[0].Content = "changed"

	conversationData, ok := storage.Get("conv-1")
	require.True(t, ok, "expected conversation to exist")
	assert.True(t, conversationData.ReadOnly)
	require.Len(t, conversationData.Turns, 1, "unexpected turn count")
	assert.Equal(t, "user", conversationData.Turns[0].Role, "unexpected role")
	assert.Equal(t, "hello", conversationData.Turns[0].Content, "unexpected content")
	assert.False(t, conversationData.LastMessageAt.IsZero(), "expected last message timestamp")
}

func TestInMemoryConversationStoragePrunesByTTL(t *testing.T) {
	now := time.Date(2026, 3, 24, 10, 0, 0, 0, time.UTC)
	storage := NewInMemoryConversationStorage(10*time.Second, 4)
	storage.now = func() time.Time {
		return now
	}

	storage.Replace("conv-1", false, []domain.Turn{{Role: "user", Content: "hello"}})

	storage.now = func() time.Time {
		return now.Add(11 * time.Second)
	}

	_, ok := storage.Get("conv-1")
	assert.False(t, ok, "conversation must be removed after ttl")
}

func TestInMemoryConversationStorageRespectsMaxTurns(t *testing.T) {
	storage := NewInMemoryConversationStorage(time.Minute, 2)
	storage.Replace("conv-1", false, []domain.Turn{
		{Role: "user", Content: "one"},
		{Role: "assistant", Content: "two"},
		{Role: "user", Content: "three"},
	})

	conversationData, ok := storage.Get("conv-1")
	require.True(t, ok, "expected conversation to exist")
	require.Len(t, conversationData.Turns, 2, "unexpected turn count after trim")
	assert.Equal(t, "two", conversationData.Turns[0].Content, "expected old turns to be trimmed")
	assert.Equal(t, "three", conversationData.Turns[1].Content, "expected latest turn")
}
