package repository

import (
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

	return copyConversation(conversationData), true
}

// Append appends turns to a conversation and updates last message timestamp.
func (s *InMemoryConversationStorage) Append(conversationID string, readOnly bool, turns ...domain.Turn) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	s.pruneLocked(now)

	conversationData := s.conversations[conversationID]
	conversationData.ReadOnly = readOnly
	conversationData.Turns = append(conversationData.Turns, turns...)
	if s.maxTurns > 0 && len(conversationData.Turns) > s.maxTurns {
		conversationData.Turns = conversationData.Turns[len(conversationData.Turns)-s.maxTurns:]
	}
	conversationData.LastMessageAt = now

	s.conversations[conversationID] = conversationData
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

func copyConversation(conversationData domain.Conversation) domain.Conversation {
	out := conversationData
	out.Turns = make([]domain.Turn, len(conversationData.Turns))
	copy(out.Turns, conversationData.Turns)
	return out
}
