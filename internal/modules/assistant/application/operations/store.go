package operations

import (
	"sync"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
)

const defaultPendingOperationTTL = 15 * time.Minute

// PendingOperationStage identifies the next input required for an operation.
type PendingOperationStage string

const (
	// PendingOperationCollecting waits for a target or another required argument.
	PendingOperationCollecting PendingOperationStage = "collecting"
	// PendingOperationConfirmation waits for explicit user confirmation.
	PendingOperationConfirmation PendingOperationStage = "confirmation"
)

// CronStartPlan is the complete pre-checked launch plan shown for confirmation.
type CronStartPlan struct {
	// Request holds the approved launch target and idempotency key for cron_job_start.
	Request tools.CronJobStartRequest
	// ScheduleExpr is the configured schedule expression shown in confirmation, when present.
	ScheduleExpr string
	// EffectiveTZ is the resolved schedule timezone shown in confirmation, when present.
	EffectiveTZ string
}

// PendingOperation is conversation-scoped transient state for a mutating action.
type PendingOperation struct {
	// Decision contains only the reviewed server fingerprint and request identity.
	Decision usecase.StackDecision
	// Type is the requested operation.
	Type OperationType
	// Stage is the current deterministic workflow stage.
	Stage PendingOperationStage
	// Target is the original unresolved target extracted by the router.
	Target string
	// Stack is the validated stack name, when resolved.
	Stack string
	// Service is the validated service name, when resolved.
	Service string
	// Replicas is the desired count for a replica change.
	Replicas *uint64
	// SelfHealPlan is the complete plan shown for confirmation.
	SelfHealPlan usecase.ServiceSelfHealPlan
	// ImagePinPlan is the complete image pin plan shown for confirmation.
	ImagePinPlan usecase.ServiceImagePinPlan
	// CronStartPlan is the complete Cron job start plan shown for confirmation.
	CronStartPlan CronStartPlan
	// Scope is stack or service for Pause Sync operations.
	Scope string
	// PauseExpiresAt is nil for a pause without expiration.
	PauseExpiresAt *time.Time
	// RemainingServicePauses supports the stack-resume confirmation warning.
	RemainingServicePauses int
	// ExpiresAt is the time after which this operation is discarded.
	ExpiresAt time.Time
}

type pendingOperationStore struct {
	mu         sync.Mutex
	operations map[string]PendingOperation
	ttl        time.Duration
	now        func() time.Time
}

func newPendingOperationStore(ttl time.Duration) *pendingOperationStore {
	if ttl <= 0 {
		ttl = defaultPendingOperationTTL
	}
	return &pendingOperationStore{operations: map[string]PendingOperation{}, ttl: ttl, now: time.Now}
}

func (s *pendingOperationStore) get(conversationID string) (PendingOperation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, ok := s.operations[conversationID]
	if !ok {
		return PendingOperation{}, false
	}
	if !op.ExpiresAt.After(s.now()) {
		delete(s.operations, conversationID)
		return PendingOperation{}, false
	}
	return op, true
}

func (s *pendingOperationStore) set(conversationID string, op PendingOperation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op.ExpiresAt = s.now().Add(s.ttl)
	s.operations[conversationID] = op
}

func (s *pendingOperationStore) delete(conversationID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.operations, conversationID)
}

func (s *pendingOperationStore) claim(conversationID string, expected PendingOperation) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.operations[conversationID]
	if !ok || !current.ExpiresAt.After(s.now()) {
		delete(s.operations, conversationID)
		return false
	}
	if current.Type != expected.Type || current.Stage != expected.Stage ||
		current.Target != expected.Target || current.Stack != expected.Stack ||
		current.Service != expected.Service || !current.ExpiresAt.Equal(expected.ExpiresAt) ||
		current.SelfHealPlan != expected.SelfHealPlan ||
		current.Decision != expected.Decision || current.ImagePinPlan != expected.ImagePinPlan ||
		current.CronStartPlan != expected.CronStartPlan ||
		!equalOptionalUint64(current.Replicas, expected.Replicas) {
		return false
	}
	if current.Scope != expected.Scope || !equalOptionalTime(current.PauseExpiresAt, expected.PauseExpiresAt) {
		return false
	}
	delete(s.operations, conversationID)
	return true
}

func equalOptionalTime(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}

func equalOptionalUint64(left, right *uint64) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}
