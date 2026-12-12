package assistant

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/selfheal"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
)

const defaultPendingOperationTTL = 15 * time.Minute

// SyncPauseTargetResolver reads GitOps-owned Pause Sync state to validate pending operation targets.
type SyncPauseTargetResolver interface {
	// GetStack returns Pause Sync state for a GitOps stack.
	GetStack(ctx context.Context, stack string) (syncpause.StackState, error)
	// GetService returns Pause Sync state for a GitOps service.
	GetService(ctx context.Context, stack, service string) (syncpause.ServiceState, error)
}

// operationFlow runs the deterministic collect, confirm, and execute workflow for supported mutations.
type operationFlow struct {
	texts           *texts.Localizer
	systemTimezone  *time.Location
	now             func() time.Time
	serviceTargets  *serviceTargetResolver
	tools           ToolExecutor
	guard           *guard.InjectionChecker
	allowedToolSet  map[string]struct{}
	prepareSelfHeal func(context.Context, string, string, bool) (usecase.ServiceSelfHealPlan, error)
	prepareImagePin func(context.Context, string, string) (usecase.ServiceImagePinAssessment, error)
	pauseTargets    SyncPauseTargetResolver
	pending         *pendingOperationStore
}

func newOperationFlow(
	config Config,
	chat llm.Completer,
	store ServiceStore,
	tools ToolExecutor,
	injectionGuard *guard.InjectionChecker,
	allowedToolSet map[string]struct{},
) *operationFlow {
	return &operationFlow{
		texts:           config.Localizer,
		systemTimezone:  config.SystemTimezone,
		now:             time.Now,
		serviceTargets:  newServiceTargetResolver(config.Localizer, config.ModelName, config.ReasoningEffort, chat, store),
		tools:           tools,
		guard:           injectionGuard,
		allowedToolSet:  allowedToolSet,
		pauseTargets:    config.SyncPauses,
		prepareSelfHeal: config.PrepareSelfHeal,
		prepareImagePin: config.PrepareImagePin,
		pending:         newPendingOperationStore(config.ConversationInMemoryTTL),
	}
}

// PendingOperationStage identifies the next input required for an operation.
type PendingOperationStage string

const (
	// PendingOperationCollecting waits for a target or another required argument.
	PendingOperationCollecting PendingOperationStage = "collecting"
	// PendingOperationConfirmation waits for explicit user confirmation.
	PendingOperationConfirmation PendingOperationStage = "confirmation"
)

// PendingOperation is conversation-scoped transient state for a mutating action.
type PendingOperation struct {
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
		current.ImagePinPlan != expected.ImagePinPlan ||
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

// An operationTurn stages the next prompt's operation until its reply is saved.
// Claims and cancellations still consume the previously published operation immediately.
type operationTurn struct {
	*operationFlow
	conversationID string
	next           *PendingOperation
	blocked        *blockedOperation
	selection      *conversation.Selection
	artifacts      []conversation.Artifact
}

type blockedOperation struct {
	restriction string
	operation   OperationType
}

func (f *operationFlow) beginTurn(conversationID string) *operationTurn {
	return &operationTurn{operationFlow: f, conversationID: conversationID}
}

func (t *operationTurn) publish() {
	if t.next != nil {
		t.pending.set(t.conversationID, *t.next)
	}
}

func (t *operationTurn) startPendingOperation(
	ctx context.Context,
	intent OperationIntent,
) (string, conversation.TokenUsage) {
	if intent.Type == OperationSyncPauseSet && intent.ExpiresAt != nil && !intent.ExpiresAt.After(t.now()) {
		return t.texts.Text("operation.pause_expiration_future"), conversation.TokenUsage{}
	}
	op := PendingOperation{
		Type:           intent.Type,
		Stage:          PendingOperationCollecting,
		Target:         intent.EffectiveTarget(),
		Replicas:       intent.Replicas,
		Scope:          strings.TrimSpace(intent.Scope),
		PauseExpiresAt: intent.ExpiresAt,
	}
	if isSelfHealOperation(op.Type) {
		return t.collectSelfHeal(ctx, op, op.Target)
	}
	if op.Type == OperationServiceImagePin {
		return t.collectImagePin(ctx, op, op.Target)
	}
	if op.Type == OperationDeploySync {
		return t.confirmOperation(op), conversation.TokenUsage{}
	}
	if op.Type == OperationSyncPauseSet || op.Type == OperationSyncPauseResume {
		return t.startPauseOperation(ctx, op)
	}
	resolution, usage, err := t.serviceTargets.resolve(ctx, op.Target)
	if err != nil {
		return t.texts.Text("operation.catalog_failed"), usage
	}
	if !resolution.ok {
		t.next = &op
		t.selection = resolution.selection
		return resolution.message, usage
	}
	op.Stack, op.Service = resolution.stack, resolution.service
	if op.Type == OperationServiceReplicasSet && op.Replicas == nil {
		t.next = &op
		return t.texts.Format("operation.ask_replicas", operationTargetData(op)), usage
	}
	return t.confirmOperation(op), usage
}

func (t *operationTurn) startPauseOperation(
	ctx context.Context,
	op PendingOperation,
) (string, conversation.TokenUsage) {
	if t.pauseTargets == nil {
		return t.texts.Text("operation.pause_unavailable"), conversation.TokenUsage{}
	}
	target := strings.Trim(strings.TrimSpace(op.Target), "/")
	op.Scope = resolvePauseScope(op.Scope, target)
	if op.Scope != string(syncpause.ScopeStack) && op.Scope != string(syncpause.ScopeService) {
		t.next = &op
		return t.texts.Text("operation.ask_scope"), conversation.TokenUsage{}
	}
	if op.Scope == string(syncpause.ScopeStack) {
		return t.startStackPauseOperation(ctx, op, target), conversation.TokenUsage{}
	}
	return t.startServicePauseOperation(ctx, op, target)
}

func resolvePauseScope(scope, target string) string {
	if scope != "" {
		return scope
	}
	if strings.Contains(target, "/") {
		return string(syncpause.ScopeService)
	}
	return string(syncpause.ScopeStack)
}

func (t *operationTurn) startStackPauseOperation(ctx context.Context, op PendingOperation, target string) string {
	op.Stack = target
	state, err := t.pauseTargets.GetStack(ctx, op.Stack)
	if err != nil {
		t.next = &op
		return t.texts.Text("operation.stack_not_found")
	}
	if op.Type == OperationSyncPauseResume {
		op.RemainingServicePauses = len(state.ServicePauses)
	}
	return t.confirmOperation(op)
}

func (t *operationTurn) startServicePauseOperation(
	ctx context.Context, op PendingOperation, target string,
) (string, conversation.TokenUsage) {
	var usage conversation.TokenUsage
	stack, service, ok := strings.Cut(target, "/")
	if !ok || strings.TrimSpace(stack) == "" || strings.TrimSpace(service) == "" {
		resolution, resolveUsage, err := t.serviceTargets.resolve(ctx, target)
		usage.Add(resolveUsage)
		if err != nil || !resolution.ok {
			t.next = &op
			t.selection = resolution.selection
			if resolution.ambiguous && resolution.message != "" {
				return resolution.message, usage
			}
			return t.texts.Text("operation.ask_gitops_service"), usage
		}
		stack, service = resolution.stack, resolution.service
	}
	op.Stack, op.Service = strings.TrimSpace(stack), strings.TrimSpace(service)
	if _, err := t.pauseTargets.GetService(ctx, op.Stack, op.Service); err != nil {
		t.next = &op
		return t.texts.Text("operation.gitops_service_not_found"), usage
	}
	return t.confirmOperation(op), usage
}

func (t *operationTurn) handlePendingOperation(
	ctx context.Context,
	message string,
) (bool, string, conversation.TokenUsage, error) {
	op, ok := t.pending.get(t.conversationID)
	if !ok {
		return false, "", conversation.TokenUsage{}, nil
	}

	switch op.Stage {
	case PendingOperationConfirmation:
		return t.handlePendingConfirmation(ctx, message, op)
	case PendingOperationCollecting:
		return t.handlePendingCollection(ctx, message, op)
	default:
		t.pending.delete(t.conversationID)
		return false, "", conversation.TokenUsage{}, nil
	}
}

func (t *operationTurn) handlePendingConfirmation(
	ctx context.Context,
	message string,
	op PendingOperation,
) (bool, string, conversation.TokenUsage, error) {
	switch parseConfirmation(message) {
	case confirmationAffirmative:
		answer, err := t.executePendingOperation(ctx, op)
		return true, answer, conversation.TokenUsage{}, err
	case confirmationNegative:
		t.pending.delete(t.conversationID)
		return true, t.texts.Text("operation.cancelled"), conversation.TokenUsage{}, nil
	case confirmationUnknown:
		if isUnrelatedPendingMessage(message) || len(strings.Fields(message)) > 1 {
			t.pending.delete(t.conversationID)
			return false, "", conversation.TokenUsage{}, nil
		}
		t.selection = t.confirmationSelection()
		return true, t.texts.Text("operation.ask_confirmation"), conversation.TokenUsage{}, nil
	default:
		t.pending.delete(t.conversationID)
		return false, "", conversation.TokenUsage{}, nil
	}
}

func (t *operationTurn) handlePendingCollection(
	ctx context.Context,
	message string,
	op PendingOperation,
) (bool, string, conversation.TokenUsage, error) {
	if parseConfirmation(message) == confirmationNegative {
		t.pending.delete(t.conversationID)
		return true, t.texts.Text("operation.cancelled"), conversation.TokenUsage{}, nil
	}
	if shouldCancelPendingCollection(op, message) {
		t.pending.delete(t.conversationID)
		return false, "", conversation.TokenUsage{}, nil
	}
	if answer, usage, handled := t.handleSpecializedPendingCollection(ctx, message, op); handled {
		return true, answer, usage, nil
	}
	return t.collectRuntimeServiceOperation(ctx, message, op)
}

func shouldCancelPendingCollection(op PendingOperation, message string) bool {
	expectsCount := op.Type == OperationServiceReplicasSet && op.Stack != "" && op.Service != "" && op.Replicas == nil
	if expectsCount && len(strings.Fields(message)) > 1 {
		return true
	}
	return isUnrelatedPendingMessage(message) && (op.Service != "" || !isServiceTargetReply(message))
}

func (t *operationTurn) handleSpecializedPendingCollection(
	ctx context.Context, message string, op PendingOperation,
) (string, conversation.TokenUsage, bool) {
	if isSelfHealOperation(op.Type) {
		answer, usage := t.collectSelfHeal(ctx, op, op.replyTarget(message))
		return answer, usage, true
	}
	if op.Type == OperationServiceImagePin {
		answer, usage := t.collectImagePin(ctx, op, op.replyTarget(message))
		return answer, usage, true
	}
	if op.Type == OperationSyncPauseSet || op.Type == OperationSyncPauseResume {
		op.Target = op.replyTarget(message)
		answer, usage := t.startPauseOperation(ctx, op)
		return answer, usage, true
	}
	return "", conversation.TokenUsage{}, false
}

func (t *operationTurn) collectRuntimeServiceOperation(
	ctx context.Context, message string, op PendingOperation,
) (bool, string, conversation.TokenUsage, error) {
	var usage conversation.TokenUsage
	if op.Stack == "" || op.Service == "" {
		resolution, resolutionUsage, err := t.serviceTargets.resolve(ctx, op.replyTarget(message))
		usage.Add(resolutionUsage)
		if err != nil {
			resolution.message = t.texts.Text("operation.catalog_failed")
		}
		if !resolution.ok {
			t.next = &op
			t.selection = resolution.selection
			return true, resolution.message, usage, nil
		}
		op.Stack, op.Service = resolution.stack, resolution.service
	}
	if op.Type == OperationServiceReplicasSet && op.Replicas == nil {
		replicas, replicasOK := parseReplicas(message)
		if !replicasOK {
			t.next = &op
			question := t.texts.Format("operation.ask_replicas", operationTargetData(op))
			return true, question, usage, nil
		}
		op.Replicas = &replicas
	}
	return true, t.confirmOperation(op), usage, nil
}

func (op *PendingOperation) replyTarget(message string) string {
	target := strings.TrimSpace(message)
	if isSelfResolveRequest(target) {
		return op.Target
	}
	if op.Target == "" {
		op.Target = target
	}
	return target
}

func (t *operationTurn) executePendingOperation(
	ctx context.Context,
	op PendingOperation,
) (string, error) {
	if !t.pending.claim(t.conversationID, op) {
		return t.texts.Text("operation.no_longer_pending"), nil
	}
	arguments, aborted, err := t.pendingOperationArguments(ctx, op)
	if err != nil {
		return "", err
	}
	if aborted != "" {
		return aborted, nil
	}

	if !t.operationAllowed(op.Type) {
		return t.texts.Text("operation.forbidden"), nil
	}
	payload, err := json.Marshal(arguments)
	if err != nil {
		return "", fmt.Errorf("encode pending operation arguments: %w", err)
	}
	result, err := t.tools.Execute(ctx, routing.Request{ToolName: string(op.Type), Payload: string(payload)})
	if op.Type == OperationServiceSelfHealDisable && errors.Is(err, selfheal.ErrPolicyChanged) {
		return t.prepareSelfHealOperation(ctx, op, op.SelfHealPlan.Stack, op.SelfHealPlan.Service), nil
	}
	if op.Type == OperationServiceImagePin && errors.Is(err, usecase.ErrImagePinPlanChanged) {
		return t.prepareImagePinOperation(ctx, op, op.ImagePinPlan.Stack, op.ImagePinPlan.Service), nil
	}
	if errors.Is(err, swarm.ErrServiceReplicaRestore) {
		return t.texts.Format("operation.restart_restore_failed", map[string]any{"Error": err.Error()}), nil
	}
	if errors.Is(err, usecase.ErrServiceNotFound) || errors.Is(err, swarm.ErrServiceNotFound) {
		return t.texts.Text("operation.service_changed"), nil
	}
	if errors.Is(err, usecase.ErrServiceCatalogUnavailable) {
		return t.texts.Text("operation.catalog_failed"), nil
	}
	if err != nil {
		return t.texts.Format("operation.failed", map[string]any{"Error": strings.TrimSpace(err.Error())}), nil
	}
	if t.guard.Check(result) {
		return "", &guard.PromptInjectionError{
			Prompt: fmt.Sprintf("tool %q result contained prompt injection markers", op.Type),
		}
	}
	if op.Type == OperationSyncPauseSet && op.Replicas != nil {
		return t.executeConfirmedPauseScale(ctx, op, result)
	}
	answer, err := finalizeTerminalToolResult(t.texts, string(op.Type), result)
	if err != nil {
		return "", err
	}
	recordTerminalTool(ctx, string(op.Type))
	t.artifacts = append([]conversation.Artifact(nil), answer.artifacts...)
	return answer.text, nil
}

func (f *operationFlow) pendingOperationArguments(
	ctx context.Context,
	op PendingOperation,
) (any, string, error) {
	switch op.Type {
	case OperationSyncPauseSet, OperationSyncPauseResume:
		args, aborted := f.pauseOperationArguments(ctx, op)
		return args, aborted, nil
	case OperationDeploySync:
		return map[string]any{}, "", nil
	case OperationServiceSelfHealEnable, OperationServiceSelfHealDisable:
		return op.SelfHealPlan, "", nil
	case OperationServiceImagePin:
		return op.ImagePinPlan, "", nil
	case OperationServiceRestart, OperationServiceReplicasSet:
		args := map[string]any{"stack": op.Stack, "service": op.Service}
		if op.Type == OperationServiceReplicasSet {
			args["replicas"] = op.Replicas
		}
		return args, "", nil
	default:
		return nil, "", fmt.Errorf("unsupported pending operation %q", op.Type)
	}
}

func (t *operationTurn) confirmOperation(op PendingOperation) string {
	op.Stage = PendingOperationConfirmation
	t.stageConfirmation(op)
	return t.confirmationMessage(op)
}

func (t *operationTurn) stageConfirmation(op PendingOperation) {
	t.next = &op
	t.selection = t.confirmationSelection()
}

func (t *operationTurn) confirmationSelection() *conversation.Selection {
	yes := t.texts.Text("operation.confirm_yes")
	no := t.texts.Text("operation.confirm_no")
	return &conversation.Selection{Options: []conversation.SelectionOption{
		{Label: yes, Value: yes},
		{Label: no, Value: no},
	}}
}

func (f *operationFlow) operationAllowed(operation OperationType) bool {
	if _, ok := f.allowedToolSet[string(operation)]; len(f.allowedToolSet) > 0 && !ok {
		return false
	}
	if !isSelfHealOperation(operation) && operation != OperationServiceImagePin {
		return true
	}
	switch {
	case isSelfHealOperation(operation):
		if f.prepareSelfHeal == nil {
			return false
		}
	case operation == OperationServiceImagePin:
		if f.prepareImagePin == nil {
			return false
		}
	}
	return slices.ContainsFunc(f.tools.Definitions(), func(tool routing.ToolDefinition) bool {
		return string(tool.Name) == string(operation) && tool.Writable && tool.Terminal
	})
}

func (f *operationFlow) pauseOperationArguments(
	ctx context.Context,
	op PendingOperation,
) (map[string]any, string) {
	if f.pauseTargets == nil {
		return nil, f.texts.Text("operation.pause_unavailable")
	}
	arguments := map[string]any{"scope": op.Scope, "stack": op.Stack}
	if op.Scope == string(syncpause.ScopeService) {
		arguments["service"] = op.Service
	}
	if op.Type == OperationSyncPauseSet {
		arguments["expires_at"] = op.PauseExpiresAt
	}
	if op.Scope == string(syncpause.ScopeStack) {
		if !f.stackPauseTargetValid(ctx, op.Stack) {
			return nil, f.texts.Text("operation.gitops_stack_changed")
		}
		return arguments, ""
	}
	if !f.servicePauseTargetValid(ctx, op.Stack, op.Service) {
		return nil, f.texts.Text("operation.gitops_service_changed")
	}
	return arguments, ""
}

func (f *operationFlow) stackPauseTargetValid(ctx context.Context, stack string) bool {
	_, err := f.pauseTargets.GetStack(ctx, stack)
	return err == nil
}

func (f *operationFlow) servicePauseTargetValid(ctx context.Context, stack, service string) bool {
	_, err := f.pauseTargets.GetService(ctx, stack, service)
	return err == nil
}

func (t *operationTurn) executeConfirmedPauseScale(
	ctx context.Context,
	op PendingOperation,
	pauseResult string,
) (string, error) {
	pauseAnswer, err := finalizeTerminalToolResult(t.texts, string(op.Type), pauseResult)
	if err != nil {
		return "", err
	}
	if op.Scope != string(syncpause.ScopeService) {
		return t.texts.Format("operation.scale_scope_required", map[string]any{"PauseResult": pauseAnswer.text}), nil
	}
	retry := PendingOperation{Type: OperationServiceReplicasSet, Stage: PendingOperationConfirmation,
		Target: op.Stack + "/" + op.Service, Stack: op.Stack, Service: op.Service, Replicas: op.Replicas}
	if !t.operationAllowed(OperationServiceReplicasSet) {
		t.stageConfirmation(retry)
		return t.texts.Format("operation.scale_forbidden", map[string]any{"PauseResult": pauseAnswer.text}), nil
	}
	scalePayload, err := json.Marshal(map[string]any{
		"stack": op.Stack, "service": op.Service, "replicas": op.Replicas,
	})
	if err != nil {
		return "", err
	}
	scaleResult, scaleErr := t.tools.Execute(ctx, routing.Request{
		ToolName: serviceReplicasSetTool, Payload: string(scalePayload),
	})
	if scaleErr != nil {
		t.stageConfirmation(retry)
		return t.texts.Format("operation.scale_failed", map[string]any{
			"PauseResult": pauseAnswer.text, "Error": strings.TrimSpace(scaleErr.Error()),
		}), nil
	}
	if t.guard.Check(scaleResult) {
		return "", &guard.PromptInjectionError{Prompt: "replica tool result contained prompt injection markers"}
	}
	scaleAnswer, err := finalizeTerminalToolResult(t.texts, serviceReplicasSetTool, scaleResult)
	if err != nil {
		return "", err
	}
	recordTerminalTool(ctx, string(op.Type))
	recordTerminalTool(ctx, serviceReplicasSetTool)
	return pauseAnswer.text + " " + scaleAnswer.text, nil
}

func isSelfResolveRequest(message string) bool {
	switch strings.ToLower(strings.TrimSpace(message)) {
	case "найди сам", "найдите сами", "определи сам", "find it", "find it yourself", "resolve it":
		return true
	default:
		return false
	}
}

func (f *operationFlow) confirmationMessage(op PendingOperation) string {
	data := operationTargetData(op)
	switch op.Type {
	case OperationDeploySync:
		return f.texts.Text("operation.confirm_sync")
	case OperationServiceReplicasSet:
		return f.confirmReplicaCount("operation.confirm_replicas", *op.Replicas, data)
	case OperationSyncPauseSet:
		return f.confirmPause(op, data)
	case OperationSyncPauseResume:
		if op.Scope == string(syncpause.ScopeService) {
			return f.texts.Format("operation.confirm_resume_service", data)
		}
		question := f.texts.Format("operation.confirm_resume_stack", data)
		if count := op.RemainingServicePauses; count > 0 {
			question += " " + f.texts.Plural("operation.remaining_pauses", count, map[string]any{"Count": count})
		}
		return question
	case OperationServiceRestart:
		return f.texts.Format("operation.confirm_restart", data)
	case OperationServiceSelfHealEnable:
		return f.texts.Format("operation.confirm_self_heal", f.selfHealMessageData(op.SelfHealPlan))
	case OperationServiceSelfHealDisable:
		return f.texts.Format("operation.confirm_self_heal_disable", f.selfHealMessageData(op.SelfHealPlan))
	case OperationServiceImagePin:
		return f.texts.Format("operation.confirm_image_pin", imagePinMessageData(op.ImagePinPlan))
	default:
		return ""
	}
}

func (f *operationFlow) confirmPause(op PendingOperation, data map[string]any) string {
	scope := string(syncpause.ScopeStack)
	if op.Scope == string(syncpause.ScopeService) {
		scope = string(syncpause.ScopeService)
	}
	suffix := ""
	if op.PauseExpiresAt != nil {
		data["Until"] = fmt.Sprintf(
			"%s (%s)",
			op.PauseExpiresAt.In(f.systemTimezone).Format(time.RFC3339),
			f.systemTimezone.String(),
		)
		suffix = "_until"
	}
	if op.Replicas != nil {
		return f.confirmReplicaCount("operation.confirm_pause_scale_"+scope+suffix, *op.Replicas, data)
	}
	return f.texts.Format("operation.confirm_pause_"+scope+suffix, data)
}

func (f *operationFlow) confirmReplicaCount(id string, count uint64, data map[string]any) string {
	data["Count"] = count
	// go-i18n accepts signed integers. For larger values preserve the last two
	// digits (used by Russian plurals) and the distinction from English singular.
	pluralCount := count
	if pluralCount > math.MaxInt64 {
		const pluralSuffixBase = 100
		pluralCount = pluralSuffixBase + count%pluralSuffixBase
	}
	return f.texts.Plural(id, int64(pluralCount), data)
}

func operationTargetData(op PendingOperation) map[string]any {
	return map[string]any{"Stack": op.Stack, "Service": op.Service}
}

type confirmationValue uint8

const (
	confirmationUnknown confirmationValue = iota
	confirmationAffirmative
	confirmationNegative
)

func parseConfirmation(message string) confirmationValue {
	switch strings.ToLower(strings.TrimSpace(message)) {
	case "да", "yes", "confirm", "подтверждаю":
		return confirmationAffirmative
	case "нет", "no", "cancel", "отмена", "отменить":
		return confirmationNegative
	default:
		return confirmationUnknown
	}
}

func parseReplicas(message string) (uint64, bool) {
	value, err := strconv.ParseUint(strings.TrimSpace(message), 10, 64)
	return value, err == nil && value > 0
}

func isServiceReferenceReply(message string) bool {
	stack, service, ok := strings.Cut(strings.TrimSpace(message), "/")
	return ok && stack != "" && service != "" && !strings.Contains(service, "/") &&
		!strings.ContainsFunc(message, unicode.IsSpace)
}

func isServiceTargetReply(message string) bool {
	if isServiceReferenceReply(message) {
		return true
	}
	value := strings.TrimSpace(message)
	if value == "" {
		return false
	}
	for _, ch := range value {
		if !unicode.IsLetter(ch) && !unicode.IsDigit(ch) && ch != '-' && ch != '_' && ch != '.' {
			return false
		}
	}
	return true
}

func isUnrelatedPendingMessage(message string) bool {
	normalized := strings.ToLower(strings.TrimSpace(message))
	if strings.ContainsAny(normalized, "?？") {
		return true
	}
	prefixes := []string{
		"покажи ", "расскажи ", "почему ", "как ", "что ",
		"show ", "list ", "why ", "how ", "what ",
	}
	for _, prefix := range prefixes {
		if strings.HasPrefix(normalized, prefix) {
			return true
		}
	}
	for _, action := range []string{"перезапусти", "перезапустить", "restart", "реплик", "scale"} {
		if strings.Contains(normalized, action) {
			return true
		}
	}
	return false
}
