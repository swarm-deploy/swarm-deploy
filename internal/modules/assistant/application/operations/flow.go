package operations

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	crondomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/selfheal"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// Config contains settings and optional hooks for deterministic mutating operations.
type Config struct {
	// Deletions prepares an exact stack review.
	Deletions *usecase.StackDeletion
	// Localizer renders localized operation prompts and results.
	Localizer *texts.Localizer
	// SystemTimezone formats pause expiration times.
	SystemTimezone *time.Location
	// ModelName selects the model for target resolution fallback.
	ModelName string
	// ReasoningEffort configures optional reasoning effort for target resolution fallback.
	ReasoningEffort string
	// PendingTTL sets the expiration duration for staged operations.
	PendingTTL time.Duration
	// SyncPauses optionally validates Pause Sync targets.
	SyncPauses SyncPauseTargetResolver
	// PrepareSelfHeal optionally prepares a self-heal GitOps proposal.
	PrepareSelfHeal func(
		ctx context.Context, stack, service string, desiredEnabled bool,
	) (usecase.ServiceSelfHealPlan, error)
	// PrepareImagePin optionally assesses running images against Git for an exact service.
	PrepareImagePin func(
		ctx context.Context, stack, service string,
	) (usecase.ServiceImagePinAssessment, error)
	// CronJobs optionally reads discovered Cron jobs for cron_job_start preparation.
	CronJobs crondomain.Reader
}

// Flow runs the deterministic collect, confirm, and execute workflow for supported mutations.
type Flow struct {
	deletions       *usecase.StackDeletion
	texts           *texts.Localizer
	systemTimezone  *time.Location
	now             func() time.Time
	serviceTargets  *serviceTargetResolver
	tools           routing.Executor
	guard           *guard.InjectionChecker
	allowedToolSet  map[string]struct{}
	prepareSelfHeal func(context.Context, string, string, bool) (usecase.ServiceSelfHealPlan, error)
	prepareImagePin func(context.Context, string, string) (usecase.ServiceImagePinAssessment, error)
	cronJobs        crondomain.Reader
	pauseTargets    SyncPauseTargetResolver
	pending         *pendingOperationStore
}

// NewFlow creates a deterministic operation workflow.
func NewFlow(
	cfg Config,
	chat domain.Completer,
	store ServiceStore,
	tools routing.Executor,
	injectionGuard *guard.InjectionChecker,
	allowedToolSet map[string]struct{},
) *Flow {
	return &Flow{
		texts:           cfg.Localizer,
		systemTimezone:  cfg.SystemTimezone,
		now:             time.Now,
		serviceTargets:  newServiceTargetResolver(cfg.Localizer, cfg.ModelName, cfg.ReasoningEffort, chat, store),
		tools:           tools,
		guard:           injectionGuard,
		allowedToolSet:  allowedToolSet,
		pauseTargets:    cfg.SyncPauses,
		prepareSelfHeal: cfg.PrepareSelfHeal,
		deletions:       cfg.Deletions,
		prepareImagePin: cfg.PrepareImagePin,
		cronJobs:        cfg.CronJobs,
		pending:         newPendingOperationStore(cfg.PendingTTL),
	}
}

// SetClock overrides the flow and pending store clock for deterministic tests.
func (f *Flow) SetClock(now func() time.Time) {
	f.now = now
	f.pending.now = now
}

// Pending returns the currently staged operation for conversationID, if any.
func (f *Flow) Pending(conversationID string) (PendingOperation, bool) {
	return f.pending.get(conversationID)
}

// SetPending stages an operation directly for conversationID.
func (f *Flow) SetPending(conversationID string, op PendingOperation) {
	f.pending.set(conversationID, op)
}

// BlockedOperation records why a mutating operation was blocked without starting.
type BlockedOperation struct {
	// Restriction identifies the policy that blocked the operation.
	Restriction string
	// Operation identifies the requested mutating operation.
	Operation OperationType
}

// Turn stages the next prompt's operation until its reply is saved.
// Claims and cancellations still consume the previously published operation immediately.
type Turn struct {
	*Flow
	conversationID string
	next           *PendingOperation
	blocked        *BlockedOperation
	selection      *domain.Selection
	navigation     []domain.Navigation
	artifacts      []domain.Artifact
	toolCalls      []domain.ToolCall
	reportToolCall func(int, domain.ToolCall, bool)
}

// BeginTurn starts a conversation-scoped turn against the operation flow.
func (f *Flow) BeginTurn(conversationID string) *Turn {
	return &Turn{Flow: f, conversationID: conversationID}
}

// ConversationID returns the conversation bound to this turn.
func (t *Turn) ConversationID() string { return t.conversationID }

// ObserveToolCalls sets the live invocation reporter for confirmed operations.
func (t *Turn) ObserveToolCalls(report func(int, domain.ToolCall, bool)) {
	t.reportToolCall = report
}

// ToolCalls returns the invocation metadata for confirmed operations in this turn.
func (t *Turn) ToolCalls() []domain.ToolCall {
	return t.toolCalls
}

func (t *Turn) executeTool(ctx context.Context, name, payload string) (string, error) {
	index := len(t.toolCalls)
	call := domain.ToolCall{
		Name: name, Arguments: payload, StartedAt: t.now().Round(0), ConfirmedOperation: true,
	}
	if t.reportToolCall != nil {
		t.reportToolCall(index, call, false)
	}

	result, err := t.tools.Execute(ctx, routing.Request{ToolName: name, Payload: payload})
	call.FinishedAt = t.now().Round(0)
	if err != nil {
		call.Error = "confirmed operation failed"
	}
	// The operation result stays in the deterministic confirmation flow.
	t.toolCalls = append(t.toolCalls, call)
	if t.reportToolCall != nil {
		t.reportToolCall(index, call, false)
	}
	return result, err
}

// Selection returns any structured selection staged for the reply.
func (t *Turn) Selection() *domain.Selection { return t.selection }

// SetSelection attaches structured reply options to the turn.
func (t *Turn) SetSelection(selection *domain.Selection) { t.selection = selection }

// Artifacts returns any artifacts produced during this turn.
func (t *Turn) Artifacts() []domain.Artifact { return t.artifacts }

// Navigation returns the destinations attached to this reply.
func (t *Turn) Navigation() []domain.Navigation { return t.navigation }

// SetTerminalOutputs attaches the structured outputs of a completed tool.
func (t *Turn) SetTerminalOutputs(answer TerminalToolResult) {
	t.artifacts = answer.Artifacts
	t.navigation = answer.Navigation
}

// Blocked returns any blocked operation outcome recorded during this turn.
func (t *Turn) Blocked() *BlockedOperation { return t.blocked }

// SetBlocked records a blocked operation outcome on this turn.
func (t *Turn) SetBlocked(restriction string, op OperationType) {
	t.blocked = &BlockedOperation{Restriction: restriction, Operation: op}
}

// Publish commits any staged next pending operation after the reply has been persisted.
func (t *Turn) Publish() {
	if t.next != nil {
		t.pending.set(t.conversationID, *t.next)
	}
}

// StartPending validates and stages a new pending operation from a model-prepared intent.
func (t *Turn) StartPending(
	ctx context.Context,
	intent OperationIntent,
) (string, domain.TokenUsage) {
	if intent.Type == OperationSyncPauseSet && intent.ExpiresAt != nil && !intent.ExpiresAt.After(t.now()) {
		return t.texts.Text("operation.pause_expiration_future"), domain.TokenUsage{}
	}
	op := PendingOperation{
		Type:           intent.Type,
		Stage:          PendingOperationCollecting,
		Target:         intent.EffectiveTarget(),
		Replicas:       intent.Replicas,
		Scope:          strings.TrimSpace(intent.Scope),
		PauseExpiresAt: intent.ExpiresAt,
	}
	if stackDecision(op.Type) {
		return t.collectDeletion(ctx, op, op.Target), domain.TokenUsage{}
	}
	if isSelfHealOperation(op.Type) {
		return t.collectSelfHeal(ctx, op, op.Target)
	}
	if op.Type == OperationServiceImagePin {
		return t.collectImagePin(ctx, op, op.Target)
	}
	if op.Type == OperationCronJobStart {
		return t.collectCronJobStart(ctx, op, op.Target)
	}
	if op.Type == OperationDeploySync {
		return t.confirmOperation(op), domain.TokenUsage{}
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

func (t *Turn) startPauseOperation(
	ctx context.Context,
	op PendingOperation,
) (string, domain.TokenUsage) {
	if t.pauseTargets == nil {
		return t.texts.Text("operation.pause_unavailable"), domain.TokenUsage{}
	}
	target := strings.Trim(strings.TrimSpace(op.Target), "/")
	op.Scope = resolvePauseScope(op.Scope, target)
	if op.Scope != string(syncpause.ScopeStack) && op.Scope != string(syncpause.ScopeService) {
		t.next = &op
		return t.texts.Text("operation.ask_scope"), domain.TokenUsage{}
	}
	if op.Scope == string(syncpause.ScopeStack) {
		return t.startStackPauseOperation(ctx, op, target), domain.TokenUsage{}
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

func (t *Turn) startStackPauseOperation(ctx context.Context, op PendingOperation, target string) string {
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

func (t *Turn) startServicePauseOperation(
	ctx context.Context, op PendingOperation, target string,
) (string, domain.TokenUsage) {
	var usage domain.TokenUsage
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

// HandlePending processes a user message against any active staged operation for the conversation.
func (t *Turn) HandlePending(
	ctx context.Context,
	message string,
) (bool, string, domain.TokenUsage, error) {
	op, ok := t.pending.get(t.conversationID)
	if !ok {
		return false, "", domain.TokenUsage{}, nil
	}

	switch op.Stage {
	case PendingOperationConfirmation:
		return t.handlePendingConfirmation(ctx, message, op)
	case PendingOperationCollecting:
		return t.handlePendingCollection(ctx, message, op)
	default:
		t.pending.delete(t.conversationID)
		return false, "", domain.TokenUsage{}, nil
	}
}

func (t *Turn) handlePendingConfirmation(
	ctx context.Context,
	message string,
	op PendingOperation,
) (bool, string, domain.TokenUsage, error) {
	switch parseConfirmation(message) {
	case confirmationAffirmative:
		if err := domain.BeginCommit(ctx); err != nil {
			return true, "", domain.TokenUsage{}, err
		}
		answer, err := t.executePendingOperation(ctx, op)
		return true, answer, domain.TokenUsage{}, err
	case confirmationNegative:
		t.pending.delete(t.conversationID)
		return true, t.texts.Text("operation.cancelled"), domain.TokenUsage{}, nil
	case confirmationUnknown:
		if isUnrelatedPendingMessage(message) || len(strings.Fields(message)) > 1 {
			t.pending.delete(t.conversationID)
			return false, "", domain.TokenUsage{}, nil
		}
		t.selection = t.confirmationSelection()
		return true, t.texts.Text("operation.ask_confirmation"), domain.TokenUsage{}, nil
	default:
		t.pending.delete(t.conversationID)
		return false, "", domain.TokenUsage{}, nil
	}
}

func (t *Turn) handlePendingCollection(
	ctx context.Context,
	message string,
	op PendingOperation,
) (bool, string, domain.TokenUsage, error) {
	if parseConfirmation(message) == confirmationNegative {
		t.pending.delete(t.conversationID)
		return true, t.texts.Text("operation.cancelled"), domain.TokenUsage{}, nil
	}
	if shouldCancelPendingCollection(op, message) {
		t.pending.delete(t.conversationID)
		return false, "", domain.TokenUsage{}, nil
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

func (t *Turn) handleSpecializedPendingCollection(
	ctx context.Context, message string, op PendingOperation,
) (string, domain.TokenUsage, bool) {
	if isSelfHealOperation(op.Type) {
		answer, usage := t.collectSelfHeal(ctx, op, op.replyTarget(message))
		return answer, usage, true
	}
	if stackDecision(op.Type) {
		return t.collectDeletion(ctx, op, op.replyTarget(message)), domain.TokenUsage{}, true
	}
	if op.Type == OperationServiceImagePin {
		answer, usage := t.collectImagePin(ctx, op, op.replyTarget(message))
		return answer, usage, true
	}
	if op.Type == OperationCronJobStart {
		answer, usage := t.collectCronJobStart(ctx, op, op.replyTarget(message))
		return answer, usage, true
	}
	if op.Type == OperationSyncPauseSet || op.Type == OperationSyncPauseResume {
		op.Target = op.replyTarget(message)
		answer, usage := t.startPauseOperation(ctx, op)
		return answer, usage, true
	}
	return "", domain.TokenUsage{}, false
}

func (t *Turn) collectRuntimeServiceOperation(
	ctx context.Context, message string, op PendingOperation,
) (bool, string, domain.TokenUsage, error) {
	var usage domain.TokenUsage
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

func (t *Turn) executePendingOperation(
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

	if !t.OperationAllowed(op.Type) {
		return t.texts.Text("operation.forbidden"), nil
	}
	payload, err := json.Marshal(arguments)
	if err != nil {
		return "", fmt.Errorf("encode pending operation arguments: %w", err)
	}
	result, err := t.executeTool(ctx, string(op.Type), string(payload))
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
		if op.Type == OperationCronJobStart {
			return t.formatCronStartError(op.CronStartPlan, err), nil
		}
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
	answer, err := FinalizeTerminalToolResult(t.texts, string(op.Type), result)
	if err != nil {
		return "", err
	}
	recordTerminalTool(ctx, string(op.Type))
	t.SetTerminalOutputs(answer)
	return answer.Text, nil
}

func (f *Flow) pendingOperationArguments(
	ctx context.Context,
	op PendingOperation,
) (any, string, error) {
	switch op.Type {
	case OperationSyncPauseSet, OperationSyncPauseResume:
		args, aborted := f.pauseOperationArguments(ctx, op)
		return args, aborted, nil
	case OperationStackPropose, OperationStackConfirm, OperationStackOrphan:
		return op.Decision, "", nil
	case OperationDeploySync:
		return map[string]any{}, "", nil
	case OperationServiceSelfHealEnable, OperationServiceSelfHealDisable:
		return op.SelfHealPlan, "", nil
	case OperationServiceImagePin:
		return op.ImagePinPlan, "", nil
	case OperationCronJobStart:
		return op.CronStartPlan.Request, "", nil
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

func (t *Turn) confirmOperation(op PendingOperation) string {
	op.Stage = PendingOperationConfirmation
	t.stageConfirmation(op)
	return t.confirmationMessage(op)
}

func (t *Turn) stageConfirmation(op PendingOperation) {
	t.next = &op
	t.selection = t.confirmationSelection()
}

func (t *Turn) confirmationSelection() *domain.Selection {
	yes := t.texts.Text("operation.confirm_yes")
	no := t.texts.Text("operation.confirm_no")
	return &domain.Selection{Options: []domain.SelectionOption{
		{Label: yes, Value: yes},
		{Label: no, Value: no},
	}}
}

// OperationAllowed reports whether the mutating operation is permitted by configuration and wired handlers.
func (f *Flow) OperationAllowed(operation OperationType) bool {
	if _, ok := f.allowedToolSet[string(operation)]; len(f.allowedToolSet) > 0 && !ok {
		return false
	}
	if stackDecision(operation) && f.deletions == nil {
		return false
	}
	if !stackDecision(operation) && !isSelfHealOperation(operation) &&
		operation != OperationServiceImagePin && operation != OperationCronJobStart {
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
	case operation == OperationCronJobStart:
		if f.cronJobs == nil {
			return false
		}
	}
	return slices.ContainsFunc(f.tools.Definitions(), func(tool routing.ToolDefinition) bool {
		return string(tool.Name) == string(operation) && tool.Writable && tool.Terminal
	})
}

func (f *Flow) pauseOperationArguments(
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

func (f *Flow) stackPauseTargetValid(ctx context.Context, stack string) bool {
	_, err := f.pauseTargets.GetStack(ctx, stack)
	return err == nil
}

func (f *Flow) servicePauseTargetValid(ctx context.Context, stack, service string) bool {
	_, err := f.pauseTargets.GetService(ctx, stack, service)
	return err == nil
}

func (t *Turn) executeConfirmedPauseScale(
	ctx context.Context,
	op PendingOperation,
	pauseResult string,
) (string, error) {
	pauseAnswer, err := FinalizeTerminalToolResult(t.texts, string(op.Type), pauseResult)
	if err != nil {
		return "", err
	}
	if op.Scope != string(syncpause.ScopeService) {
		return t.texts.Format("operation.scale_scope_required", map[string]any{"PauseResult": pauseAnswer.Text}), nil
	}
	retry := PendingOperation{Type: OperationServiceReplicasSet, Stage: PendingOperationConfirmation,
		Target: op.Stack + "/" + op.Service, Stack: op.Stack, Service: op.Service, Replicas: op.Replicas}
	if !t.OperationAllowed(OperationServiceReplicasSet) {
		t.stageConfirmation(retry)
		return t.texts.Format("operation.scale_forbidden", map[string]any{"PauseResult": pauseAnswer.Text}), nil
	}
	scalePayload, err := json.Marshal(map[string]any{
		"stack": op.Stack, "service": op.Service, "replicas": op.Replicas,
	})
	if err != nil {
		return "", err
	}
	replicasTool := string(config.AssistantToolNameServiceReplicasSet)
	scaleResult, scaleErr := t.executeTool(ctx, replicasTool, string(scalePayload))
	if scaleErr != nil {
		t.stageConfirmation(retry)
		return t.texts.Format("operation.scale_failed", map[string]any{
			"PauseResult": pauseAnswer.Text, "Error": strings.TrimSpace(scaleErr.Error()),
		}), nil
	}
	if t.guard.Check(scaleResult) {
		return "", &guard.PromptInjectionError{Prompt: "replica tool result contained prompt injection markers"}
	}
	scaleAnswer, err := FinalizeTerminalToolResult(t.texts, replicasTool, scaleResult)
	if err != nil {
		return "", err
	}
	recordTerminalTool(ctx, string(op.Type))
	recordTerminalTool(ctx, replicasTool)
	return pauseAnswer.Text + " " + scaleAnswer.Text, nil
}

func recordTerminalTool(ctx context.Context, toolName string) {
	oteltrace.SpanFromContext(ctx).SetAttributes(tracing.AssistantTerminalTool.String(toolName))
}

func isSelfResolveRequest(message string) bool {
	switch strings.ToLower(strings.TrimSpace(message)) {
	case "найди сам", "найдите сами", "определи сам", "find it", "find it yourself", "resolve it":
		return true
	default:
		return false
	}
}

func (f *Flow) confirmationMessage(op PendingOperation) string {
	data := operationTargetData(op)
	switch op.Type {
	case OperationStackPropose, OperationStackConfirm, OperationStackOrphan:
		return f.texts.Text("operation.stack_phase")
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
	case OperationCronJobStart:
		return f.confirmCronJobStart(op.CronStartPlan)
	default:
		return ""
	}
}

func (f *Flow) confirmPause(op PendingOperation, data map[string]any) string {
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

func (f *Flow) confirmReplicaCount(id string, count uint64, data map[string]any) string {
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

// IsAffirmativeReply reports whether message is a bare confirmation reply.
func IsAffirmativeReply(message string) bool {
	return parseConfirmation(message) == confirmationAffirmative
}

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
