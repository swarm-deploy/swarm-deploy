package chat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	appconfig "github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/messagecontext"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/operations"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/postmortem"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	crondomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/markdown"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

const (
	// MaxConversationTurns bounds the local conversation snapshot.
	MaxConversationTurns           = 24
	maxAssistantMessageBytes       = 16 * 1024
	runExecutionTimeout            = 2 * time.Minute
	conversationPersistenceTimeout = 5 * time.Second
)

// Config contains runtime assistant settings and optional workflow collaborators.
type Config struct {
	// Deletions prepares an exact stack review.
	Deletions *usecase.StackDeletion
	// MessageContexts validates the attached references before a new run is created.
	MessageContexts *messagecontext.MessageContextValidator
	// Localizer renders new assistant responses in the installation language.
	Localizer *texts.Localizer
	// MarkdownRenderer renders saved chat snapshots.
	MarkdownRenderer *markdown.Renderer
	// SystemTimezone is the validated installation-wide calendar timezone.
	SystemTimezone *time.Location
	// Enabled toggles assistant execution.
	Enabled bool
	// ModelName is the model identifier used for chat completion.
	ModelName string
	// Temperature controls model sampling temperature.
	Temperature float64
	// MaxTokens limits model output size.
	MaxTokens int
	// ReasoningEffort requests provider-supported reasoning effort; empty leaves the provider default.
	ReasoningEffort string
	// SystemPrompt appends project-specific guidance to the built-in safety prompt.
	SystemPrompt string
	// AllowedTools restricts available tool names. Empty means all tools.
	AllowedTools []string
	// ConversationInMemoryTTL is a retention time for the in-memory conversation context cache.
	ConversationInMemoryTTL time.Duration
	// ConversationHistory optionally supplies persistent chat storage; production uses SQLite.
	ConversationHistory domain.ConversationHistoryRepository
	// Artifacts supplies the neutral durable artifact catalog.
	Artifacts domain.ArtifactRepository
	// Postmortems supplies the shared postmortem application service.
	Postmortems *postmortem.Service
	// SyncPauses optionally supplies GitOps Pause Sync state for pending operation target validation.
	// Pause Sync operations are unavailable when it is nil.
	SyncPauses operations.SyncPauseTargetResolver
	// PrepareSelfHeal prepares a GitOps proposal for an exact catalog service when available.
	PrepareSelfHeal func(
		ctx context.Context, stack, service string, desiredEnabled bool,
	) (usecase.ServiceSelfHealPlan, error)
	// PrepareImagePin assesses the running task images against Git for an exact service.
	PrepareImagePin func(
		ctx context.Context, stack, service string,
	) (usecase.ServiceImagePinAssessment, error)
	// CronJobs optionally reads discovered Cron jobs for manual Cron job launch preparation.
	CronJobs crondomain.Reader
}

// Service provides assistant chat workflow with start/poll semantics and persisted chat queries.
type Service struct {
	config     Config
	guard      *guard.InjectionChecker
	operations *operations.Flow
	engine     *engine.Engine

	runs         *runManager
	historyLocks *historyLocker

	conversationStorage domain.ConversationStorage
	conversationHistory domain.ConversationHistoryRepository
	artifacts           domain.ArtifactRepository
	postmortems         *postmortem.Service

	event        dispatcher.Dispatcher
	chatObserver metrics.Assistant

	tracer trace.Tracer
}

// NewService creates the assistant chat service with provider-neutral model dependencies.
func NewService(
	cfg Config,
	conversationStorage domain.ConversationStorage,
	store operations.ServiceStore,
	completer domain.Completer,
	toolExecutor routing.Executor,
	eventDispatcher dispatcher.Dispatcher,
	assistantMetrics metrics.Assistant,
) *Service {
	allowedTools := appconfig.NormalizeAssistantToolAllowlist(cfg.AllowedTools)
	injectionGuard := guard.NewInjectionChecker()
	opFlow := operations.NewFlow(
		operations.Config{
			Localizer:       cfg.Localizer,
			SystemTimezone:  cfg.SystemTimezone,
			ModelName:       cfg.ModelName,
			ReasoningEffort: cfg.ReasoningEffort,
			PendingTTL:      cfg.ConversationInMemoryTTL,
			SyncPauses:      cfg.SyncPauses,
			PrepareSelfHeal: cfg.PrepareSelfHeal,
			PrepareImagePin: cfg.PrepareImagePin,
			Deletions:       cfg.Deletions,
			CronJobs:        cfg.CronJobs,
		},
		completer,
		store,
		toolExecutor,
		injectionGuard,
		allowedTools,
	)
	turnEngine := engine.New(
		engine.Config{
			Localizer:          cfg.Localizer,
			ModelName:          cfg.ModelName,
			Temperature:        cfg.Temperature,
			MaxTokens:          cfg.MaxTokens,
			ReasoningEffort:    cfg.ReasoningEffort,
			SystemPrompt:       cfg.SystemPrompt,
			LoadedToolCacheTTL: cfg.ConversationInMemoryTTL,
		},
		injectionGuard,
		completer,
		toolExecutor,
		allowedTools,
	)

	return &Service{
		config:              cfg,
		guard:               injectionGuard,
		operations:          opFlow,
		engine:              turnEngine,
		runs:                newRunManager(),
		historyLocks:        newHistoryLocker(),
		conversationStorage: conversationStorage,
		conversationHistory: cfg.ConversationHistory,
		artifacts:           cfg.Artifacts,
		postmortems:         cfg.Postmortems,
		event:               eventDispatcher,
		chatObserver:        assistantMetrics,
		tracer:              otel.Tracer("github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"),
	}
}

// ListArtifacts returns one stable page of durable assistant artifacts.
func (s *Service) ListArtifacts(
	ctx context.Context, filter domain.ArtifactListFilter,
) (domain.ArtifactPage, error) {
	return s.artifacts.List(ctx, filter)
}

// GeneratePostmortem creates or regenerates a postmortem from one investigated chat.
func (s *Service) GeneratePostmortem(
	ctx context.Context, sourceChatID string,
) (domain.PostmortemGenerationResult, error) {
	unlock, err := s.historyLocks.lock(ctx, sourceChatID)
	if err != nil {
		return domain.PostmortemGenerationResult{}, err
	}
	defer unlock()
	if s.runs.getActive(sourceChatID) != nil {
		return domain.PostmortemGenerationResult{}, domain.ErrChatBusy
	}

	result, err := s.postmortems.Generate(ctx, sourceChatID, domain.CurrentInvestigation{})
	if err != nil {
		return domain.PostmortemGenerationResult{}, err
	}
	if cached, ok := s.conversationStorage.Get(sourceChatID); ok {
		cached.Turns = append(cached.Turns, domain.Turn{
			Role: "assistant", Content: result.Answer, CreatedAt: result.Postmortem.UpdatedAt,
			Artifacts: []domain.Artifact{result.Artifact},
		})
		s.conversationStorage.Replace(sourceChatID, cached.ReadOnly, cached.Turns)
	}
	return result, nil
}

// GetPostmortem returns one full saved postmortem.
func (s *Service) GetPostmortem(ctx context.Context, id string) (domain.Postmortem, error) {
	return s.postmortems.Get(ctx, id)
}

// SearchPostmortems returns compact saved incident history.
func (s *Service) SearchPostmortems(
	ctx context.Context, filter domain.PostmortemSearchFilter,
) ([]domain.PostmortemSummary, error) {
	return s.postmortems.Search(ctx, filter)
}

// CancelChat is idempotent while the cancelled run is retained for polling.
func (s *Service) CancelChat(conversationID, requestID string) error {
	run := s.runs.get(strings.TrimSpace(requestID))
	if run == nil || run.conversationID != strings.TrimSpace(conversationID) {
		return domain.ErrChatNotFound
	}
	return run.requestCancel()
}

// Chat handles new assistant requests and polling requests.
func (s *Service) Chat(ctx context.Context, request domain.ChatRequest) domain.ChatResponse {
	ctx, span := s.tracer.Start(ctx, "assistant.Chat")
	defer span.End()

	conversationID := strings.TrimSpace(request.ConversationID)
	requestID := strings.TrimSpace(request.RequestID)
	message := strings.TrimSpace(request.Message)

	if conversationID != "" {
		span.SetAttributes(tracing.GenAIConversationID.String(conversationID))
	}

	waitTimeout := sanitizeWaitTimeout(request.WaitTimeoutMS)

	if requestID != "" && message == "" && len(request.Context) == 0 {
		run := s.runs.get(requestID)
		if run == nil {
			return domain.ChatResponse{
				Status:         domain.StatusFailed,
				ConversationID: conversationID,
				RequestID:      requestID,
				ErrorMessage:   s.config.Localizer.Text("chat.unknown_request"),
			}
		}
		if conversationID != "" && conversationID != run.conversationID {
			return domain.ChatResponse{
				Status:         domain.StatusFailed,
				ConversationID: conversationID,
				RequestID:      requestID,
				ErrorMessage:   s.config.Localizer.Text("chat.request_conversation_mismatch"),
			}
		}

		return awaitRun(ctx, run, waitTimeout, s.config.Localizer)
	}

	question := domain.Turn{Role: "user", Content: message, Context: slices.Clone(request.Context)}
	if err := s.config.MessageContexts.Validate(ctx, question.Context); err != nil {
		return domain.ChatResponse{RequestError: err}
	}

	if len(question.Context) > 0 && message == "" {
		return domain.ChatResponse{RequestError: &messagecontext.ValidationError{
			Code: "context_requires_message", Message: "context",
		}}
	}
	if message == "" {
		return domain.ChatResponse{
			Status:         domain.StatusFailed,
			ConversationID: conversationID,
			RequestID:      requestID,
			ErrorMessage:   s.config.Localizer.Text("chat.message_required"),
		}
	}
	if len(message) > maxAssistantMessageBytes {
		return domain.ChatResponse{
			Status:         domain.StatusFailed,
			ConversationID: conversationID,
			RequestID:      requestID,
			ErrorMessage:   s.config.Localizer.Text("chat.message_too_large"),
		}
	}

	title := strings.TrimSpace(request.Title)
	if utf8.RuneCountInString(title) > domain.ChatTitleMaxRunes {
		return domain.ChatResponse{
			Status: domain.StatusFailed, ConversationID: conversationID, RequestID: requestID,
			ErrorMessage: s.config.Localizer.Text("http.chat_title_too_long"),
		}
	}

	if requestID == "" {
		requestID = uuid.NewString()
	}

	run, created, readErr := s.runs.getOrCreate(
		ctx, requestID, conversationID, question, request.ReadOnly, s.readStoredConversationMode,
	)
	if readErr != nil {
		return s.runCreationErrorResponse(conversationID, requestID, readErr)
	}
	span.SetAttributes(tracing.GenAIConversationID.String(run.conversationID))
	if created {
		s.startRun(ctx, run, domain.SaveOptions{CreatedBy: request.CreatedBy, ReadOnly: run.readOnly, Title: title})
	}

	return awaitRun(ctx, run, waitTimeout, s.config.Localizer)
}

func (s *Service) runCreationErrorResponse(conversationID, requestID string, readErr error) domain.ChatResponse {
	msgKey := "chat.history_read_failed"
	switch {
	case errors.Is(readErr, errRequestIDConflict):
		msgKey = "chat.request_id_conflict"
	case errors.Is(readErr, errConversationBusy):
		msgKey = "chat.conversation_busy"
	case errors.Is(readErr, errReadOnlyCreation):
		msgKey = "chat.read_only_creation"
	}
	return domain.ChatResponse{
		Status:         domain.StatusFailed,
		ConversationID: conversationID,
		RequestID:      requestID,
		ErrorMessage:   s.config.Localizer.Text(msgKey),
	}
}

func (s *Service) readStoredConversationMode(ctx context.Context, id string) (bool, bool, error) {
	if s.conversationHistory != nil {
		stored, found, err := s.conversationHistory.ReadChatMetadata(ctx, id)
		return stored.ReadOnly, found, err
	}
	cached, found := s.conversationStorage.Get(id)
	return cached.ReadOnly, found, nil
}

// startRun saves the question before generation starts, so the chat survives page reloads and failed replies.
func (s *Service) startRun(ctx context.Context, run *chatRun, options domain.SaveOptions) {
	if !s.runs.acquireSlot() {
		run.finish(domain.StatusFailed, s.config.Localizer.Text("chat.busy"))
		return
	}

	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	history, ok := s.prepareRun(ctx, run, options, cancel)
	if !ok {
		cancel()
		s.runs.releaseSlot()
		return
	}
	if run.newConversation {
		s.chatObserver.RecordChatCreated()
	}

	go func() {
		defer s.runs.releaseSlot()
		defer cancel()
		s.runAssistant(runCtx, options, history, run)
	}()
}

// prepareRun rejects prompt injection, then reads model history and saves the question under one chat lock.
func (s *Service) prepareRun(
	ctx context.Context, run *chatRun, options domain.SaveOptions, cancel context.CancelFunc,
) ([]domain.Turn, bool) {
	if s.guard.Check(run.question.Content) {
		s.publishPromptRejection(ctx, run.question.Content)
		run.finish(domain.StatusRejected, s.config.Localizer.Text("chat.rejected"))
		return nil, false
	}

	unlock, err := s.historyLocks.lock(ctx, run.conversationID)
	if err != nil {
		run.finish(domain.StatusFailed, s.config.Localizer.Text("chat.save_message_failed"))
		return nil, false
	}
	defer unlock()

	history, err := s.getConversation(ctx, run.conversationID)
	if err != nil {
		run.finish(domain.StatusFailed, s.config.Localizer.Text("chat.history_read_failed"))
		return nil, false
	}

	_, err = s.persistConversation(
		ctx, run.conversationID, options, domain.TokenUsage{}, run.question,
	)
	if err != nil {
		run.finish(domain.StatusFailed, s.config.Localizer.Text("chat.save_message_failed"))
		return nil, false
	}

	run.markStarted(cancel)
	return history, true
}

func (s *Service) runAssistant(
	ctx context.Context, options domain.SaveOptions, history []domain.Turn, run *chatRun,
) {
	ctx, span := s.tracer.Start(ctx, "assistant.Run", trace.WithAttributes(
		tracing.GenAIConversationID.String(run.conversationID),
	))
	defer span.End()

	runCtx, cancel := context.WithTimeout(ctx, runExecutionTimeout)
	defer cancel()

	conversationID := run.conversationID

	run.setProgress(s.config.Localizer.Text("progress.analyze"))
	runCtx = domain.WithCommitGuard(runCtx, run.beginCommit)
	turn := s.operations.BeginTurn(conversationID)
	result, err := s.engine.Run(runCtx, turn, history, run.question, run.readOnly, run.setProgress, run.recordToolCall)

	// The cache can expire during generation. Rebuild from the snapshot read before saving the question.
	history = append(history, run.question)
	cancelled := !run.beginCommit()
	if !cancelled && result.IncidentInvestigation {
		if markErr := s.markIncidentInvestigation(ctx, conversationID); markErr != nil {
			// Keep the model context equal to the saved history: the question stays, the lost reply does not.
			s.conversationStorage.Replace(conversationID, run.readOnly, history)
			_, _ = s.persistConversation(ctx, conversationID, options, result.Usage)
			run.finish(domain.StatusFailed, s.config.Localizer.Text("chat.save_response_failed"))
			return
		}
	}
	if cancelled || err != nil {
		s.conversationStorage.Replace(conversationID, run.readOnly, history)
		s.finishUnanswered(runCtx, run, options, result.Usage, cancelled, err)
		return
	}

	answer := strings.TrimSpace(result.Answer)
	if answer == "" {
		answer = s.config.Localizer.Text("chat.no_answer")
	}

	reply := domain.Turn{
		Role: "assistant", Content: answer, Selection: turn.Selection(),
		Navigation: turn.Navigation(),
		Artifacts:  append([]domain.Artifact(nil), turn.Artifacts()...),
		ToolCalls:  append([]domain.ToolCall(nil), result.ToolCalls...),
	}

	var sequence int
	if result.PersistedReplySequence != nil {
		sequence = *result.PersistedReplySequence
		// The postmortem application service already saved this exact reply and artifact atomically.
		reply.ToolCalls = postmortemReplyToolCalls(result.ToolCalls)
		_, _ = s.persistConversation(ctx, conversationID, options, result.Usage)
	} else {
		unlock, lockErr := s.historyLocks.lock(ctx, conversationID)
		if lockErr == nil {
			defer unlock()
			sequence, err = s.persistConversation(ctx, conversationID, options, result.Usage, reply)
		} else {
			err = lockErr
		}
		if err != nil {
			// Keep the model context equal to the saved history: the question stays, the lost reply does not.
			s.conversationStorage.Replace(conversationID, run.readOnly, history)
			run.finish(domain.StatusFailed, s.config.Localizer.Text("chat.save_response_failed"))
			return
		}
	}
	turn.Publish()
	s.conversationStorage.Replace(conversationID, run.readOnly, append(history, reply))

	var answerSequence *int
	if sequence >= 0 {
		answerSequence = &sequence
	}
	run.complete(reply, answerSequence, turn.Blocked())
}

func (s *Service) markIncidentInvestigation(ctx context.Context, conversationID string) error {
	if s.conversationHistory == nil {
		return nil
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), conversationPersistenceTimeout)
	defer cancel()
	if err := s.conversationHistory.MarkIncidentInvestigation(persistCtx, conversationID); err != nil {
		slog.ErrorContext(
			ctx,
			"[assistant] failed to persist incident investigation metadata",
			slog.String("conversation_id", conversationID),
			slog.Any("err", err),
		)
		return err
	}
	return nil
}

func (s *Service) persistConversation(
	ctx context.Context,
	conversationID string,
	options domain.SaveOptions,
	usage domain.TokenUsage,
	turns ...domain.Turn,
) (int, error) {
	if s.conversationHistory == nil || (usage.IsZero() && len(turns) == 0) {
		return -1, nil
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), conversationPersistenceTimeout)
	defer cancel()
	sequence, err := s.conversationHistory.SaveTurns(
		persistCtx,
		conversationID,
		options,
		usage,
		turns...,
	)
	if err != nil {
		slog.ErrorContext(
			ctx,
			"[assistant] failed to persist conversation history",
			slog.String("conversation_id", conversationID),
			slog.Any("err", err),
		)
		return -1, err
	}
	return sequence, nil
}

func (s *Service) getConversation(ctx context.Context, conversationID string) ([]domain.Turn, error) {
	conversationData, ok := s.conversationStorage.Get(conversationID)
	if ok {
		return conversationData.Turns, nil
	}
	if s.conversationHistory == nil {
		return nil, nil
	}

	persisted, ok, err := s.conversationHistory.ReadChat(ctx, conversationID)
	if err != nil || !ok {
		return nil, err
	}

	s.conversationStorage.Replace(conversationID, persisted.ReadOnly, persisted.Turns)
	conversationData, ok = s.conversationStorage.Get(conversationID)
	if !ok {
		return nil, nil
	}

	return conversationData.Turns, nil
}

// ListChats returns persisted chats ordered by latest activity.
func (s *Service) ListChats(ctx context.Context) ([]domain.ChatSummary, error) {
	if s.conversationHistory == nil {
		return []domain.ChatSummary{}, nil
	}

	chats, err := s.conversationHistory.ReadChats(ctx)
	if err != nil {
		return nil, err
	}

	return chats, nil
}

// MarkChatRead clears unread if the viewed reply is still the latest.
func (s *Service) MarkChatRead(ctx context.Context, id string, sequence int) error {
	if s.conversationHistory == nil {
		return nil
	}
	return s.conversationHistory.MarkRead(ctx, id, sequence)
}

// RenameChat changes the title of an existing persisted chat.
func (s *Service) RenameChat(ctx context.Context, id, title string) (string, bool, error) {
	if strings.TrimSpace(id) == "" {
		return "", false, domain.ErrConversationIDRequired
	}

	normalizedTitle := strings.TrimSpace(title)
	if normalizedTitle == "" {
		return "", false, domain.ErrChatTitleRequired
	}
	if utf8.RuneCountInString(normalizedTitle) > domain.ChatTitleMaxRunes {
		return "", false, domain.ErrChatTitleTooLong
	}
	if s.conversationHistory == nil {
		return normalizedTitle, false, nil
	}

	unlock, err := s.historyLocks.lock(ctx, id)
	if err != nil {
		return "", false, err
	}
	defer unlock()

	found, err := s.conversationHistory.UpdateTitle(ctx, id, normalizedTitle)
	if err != nil {
		return "", false, fmt.Errorf("update assistant chat title: %w", err)
	}
	return normalizedTitle, found, nil
}

// GetUsage returns recorded token consumption across chats.
func (s *Service) GetUsage(
	ctx context.Context, from, to time.Time, interval domain.UsageInterval,
) ([]domain.UsageBucket, error) {
	if s.conversationHistory == nil {
		return []domain.UsageBucket{}, nil
	}
	return s.conversationHistory.ReadUsage(ctx, from, to, interval)
}

// GetChat returns one persisted chat with messages.
func (s *Service) GetChat(ctx context.Context, id string) (domain.ChatHistory, bool, error) {
	if s.conversationHistory == nil {
		return domain.ChatHistory{}, false, nil
	}

	unlock, err := s.historyLocks.lock(ctx, id)
	if err != nil {
		return domain.ChatHistory{}, false, err
	}
	defer unlock()

	// The postmortem tool commits its reply outside historyLocks. Capture the
	// poll target first so a read just before that commit can still resume it.
	active := s.activeChatRequest(id)
	stored, ok, err := s.conversationHistory.ReadChat(ctx, id)
	if err != nil || !ok {
		return domain.ChatHistory{}, ok, err
	}

	messages := make([]domain.ChatMessage, 0, len(stored.Turns))
	for _, turn := range stored.Turns {
		var references []domain.MessageContext
		if turn.Role == "user" {
			references = slices.Clone(turn.Context)
		}
		var activity []domain.Activity
		var legacyActivity []string
		if len(turn.ToolCalls) > 0 {
			activity = projectActivity(s.config.Localizer, activityCalls(turn.ToolCalls))
		} else {
			legacyActivity = slices.Clone(turn.Activity)
		}
		messages = append(messages, domain.ChatMessage{
			Sequence: turn.Sequence, CreatedAt: turn.CreatedAt, Role: turn.Role, Content: turn.Content,
			Context: references, Selection: turn.Selection,
			Activity:       activity,
			LegacyActivity: legacyActivity,
			Navigation:     turn.Navigation,
			Artifacts:      append([]domain.Artifact(nil), turn.Artifacts...),
		})
	}

	history := domain.ChatHistory{
		ID: stored.ID, Title: stored.Title, CreatedAt: stored.CreatedAt, UpdatedAt: stored.UpdatedAt,
		Unread: stored.Unread, ReadOnly: stored.ReadOnly, IncidentInvestigation: stored.IncidentInvestigation,
		Usage: stored.Usage, Messages: messages,
	}
	// A saved answer already includes the artifact, even if the worker is still finishing.
	if len(messages) > 0 && messages[len(messages)-1].Role == "user" {
		history.ActiveRequest = active
	}
	return history, true, nil
}

func (s *Service) activeChatRequest(id string) *domain.ActiveChatRequest {
	run := s.runs.getStarted(id)
	if run == nil {
		return nil
	}
	progress := run.snapshot(s.config.Localizer)
	if progress.Status != domain.StatusInProgress {
		return nil
	}
	return &domain.ActiveChatRequest{
		RequestID: run.requestID, Activity: progress.Activity, Progress: progress.Progress,
		Cancellable: progress.Cancellable,
	}
}

func (s *Service) publishPromptRejection(ctx context.Context, prompt string) {
	err := s.event.Publish(ctx, &events.AssistantPromptInjectionDetected{
		Prompt: strings.TrimSpace(prompt), Detector: events.AssistantPromptInjectionDetectorRegexp,
	})
	if err != nil {
		slog.ErrorContext(ctx, "persist prompt rejection event", "err", err)
	}
}

func postmortemReplyToolCalls(calls []domain.ToolCall) []domain.ToolCall {
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if call.Name == string(appconfig.AssistantToolNamePostmortemGenerate) && call.Error == "" {
			return append([]domain.ToolCall(nil), calls[:index]...)
		}
	}
	return nil
}

// finishUnanswered records reported usage without creating an unread assistant reply.
func (s *Service) finishUnanswered(
	ctx context.Context, run *chatRun, options domain.SaveOptions, usage domain.TokenUsage, cancelled bool, err error,
) {
	rejected := errors.Is(err, guard.ErrPromptInjection)
	if rejected {
		rejectedPrompt := run.question.Content
		var promptErr *guard.PromptInjectionError
		if errors.As(err, &promptErr) && strings.TrimSpace(promptErr.Prompt) != "" {
			rejectedPrompt = promptErr.Prompt
		}
		s.publishPromptRejection(context.WithoutCancel(ctx), rejectedPrompt)
	}
	_, _ = s.persistConversation(ctx, run.conversationID, options, usage)
	switch {
	case cancelled:
		run.finish(domain.StatusCancelled, "")
	case rejected:
		run.finish(domain.StatusRejected, s.config.Localizer.Text("chat.rejected"))
	default:
		slog.ErrorContext(ctx, "[assistant] failed to generate response",
			slog.String("conversation_id", run.conversationID), slog.String("request_id", run.requestID), slog.Any("err", err))
		run.finish(domain.StatusFailed, s.config.Localizer.Text("chat.generation_failed"))
	}
}
