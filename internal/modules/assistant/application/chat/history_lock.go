package chat

import (
	"context"
	"sync"
)

// historyLocker serializes history snapshots with publishing a saved question or reply
// for the same conversation. Idle chats retain no lock.
type historyLocker struct {
	mu    sync.Mutex
	locks map[string]chan struct{}
}

func newHistoryLocker() *historyLocker {
	return &historyLocker{locks: make(map[string]chan struct{})}
}

func (l *historyLocker) lock(ctx context.Context, id string) (func(), error) {
	for {
		l.mu.Lock()
		held := l.locks[id]
		if held == nil {
			done := make(chan struct{})
			l.locks[id] = done
			l.mu.Unlock()
			return func() {
				l.mu.Lock()
				delete(l.locks, id)
				close(done)
				l.mu.Unlock()
			}, nil
		}
		l.mu.Unlock()
		select {
		case <-held:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
