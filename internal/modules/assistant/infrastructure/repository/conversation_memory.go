package repository

import (
	"slices"
	"sync"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

var _ domain.ConversationStorage = (*InMemoryConversationStorage)(nil)

// InMemoryConversationStorage stores conversations in memory and evicts expired entries by TTL.
type InMemoryConversationStorage struct {
	mu            sync.Mutex
	ttl           time.Duration
	maxTurns      int
	conversations map[string]domain.Conversation
	now           func() time.Time
}

// NewInMemoryConversationStorage creates an in-memory conversation cache with TTL eviction.
func NewInMemoryConversationStorage(ttl time.Duration, maxTurns int) *InMemoryConversationStorage {
	return &InMemoryConversationStorage{
		ttl:           ttl,
		maxTurns:      maxTurns,
		conversations: map[string]domain.Conversation{},
		now:           time.Now,
	}
}

// Get returns conversation by id and a flag indicating whether it exists and has not expired.
func (s *InMemoryConversationStorage) Get(conversationID string) (domain.Conversation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	conversationData, ok := s.conversations[conversationID]
	if !ok {
		return domain.Conversation{}, false
	}
	if s.isExpired(conversationData, s.now()) {
		delete(s.conversations, conversationID)
		return domain.Conversation{}, false
	}

	conversationData.Turns = cloneTurns(conversationData.Turns)
	return conversationData, true
}

// Replace caches a bounded snapshot independently of any previous entry.
func (s *InMemoryConversationStorage) Replace(conversationID string, readOnly bool, turns []domain.Turn) {
	if s.maxTurns > 0 && len(turns) > s.maxTurns {
		turns = turns[len(turns)-s.maxTurns:]
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	s.pruneLocked(now)
	s.conversations[conversationID] = domain.Conversation{
		ReadOnly:      readOnly,
		Turns:         cloneTurns(turns),
		LastMessageAt: now,
	}
}

func (s *InMemoryConversationStorage) pruneLocked(now time.Time) {
	if s.ttl <= 0 {
		return
	}
	for conversationID, conversationData := range s.conversations {
		if s.isExpired(conversationData, now) {
			delete(s.conversations, conversationID)
		}
	}
}

func (s *InMemoryConversationStorage) isExpired(conversationData domain.Conversation, now time.Time) bool {
	if s.ttl <= 0 {
		return false
	}
	cutoff := now.Add(-s.ttl)
	return conversationData.LastMessageAt.IsZero() || conversationData.LastMessageAt.Before(cutoff)
}

func cloneTurns(turns []domain.Turn) []domain.Turn {
	cloned := slices.Clone(turns)
	for i := range cloned {
		cloned[i].Context = slices.Clone(cloned[i].Context)
	}
	return cloned
}
