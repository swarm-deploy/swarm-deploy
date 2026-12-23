package chat

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/operations"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

const (
	defaultPollAfterMS = 1000
	defaultWaitMS      = 12000
	maxWaitMS          = 30000
	maxConcurrentRuns  = 8
	maxRetainedRuns    = 1024
	runRetention       = 30 * time.Minute
	maxRunActivity     = 32
)

var (
	errRequestIDConflict = errors.New("request_id is already bound to another assistant request")
	errConversationBusy  = errors.New("assistant conversation already has an active request")
	errReadOnlyCreation  = errors.New("read-only can only be set when creating an assistant chat")
)

type conversationModeReader func(ctx context.Context, id string) (readOnly bool, found bool, err error)

// runManager owns in-memory active and recently finished chat runs, concurrency slots, and polling.
type runManager struct {
	mu    sync.RWMutex
	runs  map[string]*chatRun
	slots chan struct{}
}

func newRunManager() *runManager {
	return &runManager{
		runs:  map[string]*chatRun{},
		slots: make(chan struct{}, maxConcurrentRuns),
	}
}

func (m *runManager) acquireSlot() bool {
	select {
	case m.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (m *runManager) releaseSlot() {
	<-m.slots
}

func (m *runManager) get(requestID string) *chatRun {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.runs[requestID]
}

func (m *runManager) getStarted(conversationID string) *chatRun {
	m.mu.RLock()
	defer m.mu.RUnlock()

	run := m.activeLocked(conversationID)
	if run == nil || !run.isStarted() {
		return nil
	}
	return run
}

func (m *runManager) getActive(conversationID string) *chatRun {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.activeLocked(conversationID)
}

func (m *runManager) getOrCreate(
	ctx context.Context,
	requestID string,
	conversationID string,
	question domain.Turn,
	readOnly bool,
	readMode conversationModeReader,
) (*chatRun, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.pruneLocked()

	if existing := m.runs[requestID]; existing != nil {
		if (conversationID != "" && existing.conversationID != conversationID) ||
			existing.question.Content != question.Content || existing.requestedReadOnly != readOnly ||
			!slices.Equal(existing.question.Context, question.Context) {
			return nil, false, errRequestIDConflict
		}
		return existing, false, nil
	}
	run, err := m.newRunLocked(ctx, requestID, conversationID, question, readOnly, readMode)
	if err != nil {
		return nil, false, err
	}
	m.makeRoomLocked()
	m.runs[requestID] = run
	return run, true, nil
}

func (m *runManager) newRunLocked(
	ctx context.Context,
	requestID, conversationID string,
	question domain.Turn,
	readOnly bool,
	readMode conversationModeReader,
) (*chatRun, error) {
	if conversationID == "" {
		return newChatRun(requestID, uuid.NewString(), question, true, readOnly), nil
	}
	if m.activeLocked(conversationID) != nil {
		return nil, errConversationBusy
	}
	storedMode, found, err := m.conversationModeLocked(ctx, conversationID, readMode)
	if err != nil {
		return nil, err
	}
	if found && readOnly && !storedMode {
		return nil, errReadOnlyCreation
	}
	run := newChatRun(requestID, conversationID, question, !found, readOnly)
	if found {
		run.readOnly = storedMode
	}
	return run, nil
}

func (m *runManager) conversationModeLocked(
	ctx context.Context, id string, readMode conversationModeReader,
) (bool, bool, error) {
	for _, run := range m.runs {
		if run.conversationID == id && run.isStarted() {
			return run.readOnly, true, nil
		}
	}
	return readMode(ctx, id)
}

// activeLocked returns the unfinished run of a conversation. Only one run per conversation can be active.
func (m *runManager) activeLocked(conversationID string) *chatRun {
	for _, run := range m.runs {
		if run.conversationID == conversationID && !run.isFinished() {
			return run
		}
	}
	return nil
}

func (m *runManager) pruneLocked() {
	cutoff := time.Now().Add(-runRetention)
	for requestID, run := range m.runs {
		if !run.isFinished() {
			continue
		}
		if run.finishedAt.Before(cutoff) {
			delete(m.runs, requestID)
		}
	}
}

func (m *runManager) makeRoomLocked() {
	if len(m.runs) < maxRetainedRuns {
		return
	}

	type finishedRun struct {
		requestID  string
		finishedAt time.Time
	}
	finished := make([]finishedRun, 0, len(m.runs))
	for requestID, run := range m.runs {
		if run.isFinished() {
			finished = append(finished, finishedRun{requestID: requestID, finishedAt: run.finishedAt})
		}
	}
	sort.Slice(finished, func(left, right int) bool {
		return finished[left].finishedAt.Before(finished[right].finishedAt)
	})
	for _, candidate := range finished {
		if len(m.runs) < maxRetainedRuns {
			break
		}
		delete(m.runs, candidate.requestID)
	}
}

func awaitRun(ctx context.Context, run *chatRun, waitTimeout time.Duration) domain.ChatResponse {
	select {
	case <-run.done:
		return run.snapshot()
	default:
	}

	timer := time.NewTimer(waitTimeout)
	defer timer.Stop()

	select {
	case <-run.done:
		return run.snapshot()
	case <-timer.C:
		response := run.snapshot()
		response.PollAfterMS = defaultPollAfterMS
		return response
	case <-ctx.Done():
		response := run.snapshot()
		response.PollAfterMS = defaultPollAfterMS
		return response
	}
}

func sanitizeWaitTimeout(timeoutMS int) time.Duration {
	if timeoutMS <= 0 {
		timeoutMS = defaultWaitMS
	}
	if timeoutMS > maxWaitMS {
		timeoutMS = maxWaitMS
	}

	return time.Duration(timeoutMS) * time.Millisecond
}

type chatRun struct {
	requestID         string
	conversationID    string
	question          domain.Turn
	newConversation   bool
	readOnly          bool
	requestedReadOnly bool

	done chan struct{}

	mu         sync.RWMutex
	status     domain.Status
	started    bool
	cancel     context.CancelFunc
	cancelled  bool
	answer     string
	sequence   *int
	error      string
	finishedAt time.Time
	activity   []string
	selection  *domain.Selection
	navigation []domain.Navigation
	artifacts  []domain.Artifact
	blocked    *operations.BlockedOperation
}

func newChatRun(requestID, conversationID string, question domain.Turn, newConversation, readOnly bool) *chatRun {
	return &chatRun{
		requestID:         requestID,
		conversationID:    conversationID,
		question:          question,
		newConversation:   newConversation,
		readOnly:          readOnly,
		requestedReadOnly: readOnly,
		done:              make(chan struct{}),
		status:            domain.StatusInProgress,
	}
}

// markStarted records that the question was accepted and saved, so a new conversation ID can be exposed.
func (r *chatRun) markStarted(cancel context.CancelFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.started = true
	r.cancel = cancel
}

func (r *chatRun) requestCancel() error {
	r.mu.Lock()
	if r.cancelled {
		r.mu.Unlock()
		return nil
	}
	cancel := r.cancel
	if cancel == nil {
		r.mu.Unlock()
		return domain.ErrNotCancellable
	}
	r.cancelled = true
	r.cancel = nil
	r.mu.Unlock()
	cancel()
	return nil
}

// beginCommit and requestCancel compete under the same lock. Only the worker
// finishes the run, after all work and accounting have stopped.
func (r *chatRun) beginCommit() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cancel = nil
	return !r.cancelled
}

func (r *chatRun) isStarted() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.started
}

func (r *chatRun) addActivity(message string) {
	message = strings.TrimSpace(message)
	if message == "" {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.activity) > 0 && r.activity[len(r.activity)-1] == message {
		return
	}
	if len(r.activity) >= maxRunActivity {
		copy(r.activity, r.activity[1:])
		r.activity[len(r.activity)-1] = message
	} else {
		r.activity = append(r.activity, message)
	}
}

func (r *chatRun) activitySnapshot() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return append([]string(nil), r.activity...)
}

func (r *chatRun) isFinished() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.status != domain.StatusInProgress
}

func (r *chatRun) finish(status domain.Status, errorMessage string) {
	r.finishResult(status, domain.Turn{}, errorMessage, nil, nil)
}

func (r *chatRun) complete(reply domain.Turn, sequence *int, blocked *operations.BlockedOperation) {
	r.finishResult(domain.StatusCompleted, reply, "", sequence, blocked)
}

func (r *chatRun) finishResult(
	status domain.Status,
	reply domain.Turn,
	errorMessage string,
	sequence *int,
	blocked *operations.BlockedOperation,
) {
	r.mu.Lock()
	if r.status != domain.StatusInProgress {
		r.mu.Unlock()
		return
	}

	r.cancel = nil
	r.status = status
	r.answer = strings.TrimSpace(reply.Content)
	r.sequence = sequence
	r.selection = reply.Selection
	r.navigation = reply.Navigation
	r.artifacts = reply.Artifacts
	if blocked != nil {
		blockedCopy := *blocked
		r.blocked = &blockedCopy
	}
	r.error = strings.TrimSpace(errorMessage)
	r.finishedAt = time.Now()
	r.mu.Unlock()

	close(r.done)
}

func (r *chatRun) snapshot() domain.ChatResponse {
	r.mu.RLock()
	defer r.mu.RUnlock()

	conversationID := r.conversationID
	readOnly := new(r.readOnly)
	if r.newConversation && !r.started {
		// The conversation was never saved, so clients must not open it.
		conversationID = ""
		readOnly = nil
	}
	response := domain.ChatResponse{
		Status:         r.status,
		Cancellable:    r.cancel != nil,
		ConversationID: conversationID,
		RequestID:      r.requestID,
		ReadOnly:       readOnly,
		Answer:         r.answer,
		AnswerSequence: r.sequence,
		ErrorMessage:   r.error,
		Activity:       append([]string(nil), r.activity...),
		Selection:      r.selection,
		Navigation:     append([]domain.Navigation(nil), r.navigation...),
		Artifacts:      append([]domain.Artifact(nil), r.artifacts...),
	}
	if r.blocked != nil {
		response.Outcome = domain.ChatOutcomeOperationBlocked
		response.Restriction = r.blocked.Restriction
		response.Operation = string(r.blocked.Operation)
	}
	return response
}
