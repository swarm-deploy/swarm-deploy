package assistant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	appconfig "github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/artifact"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem"
	postmortemmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/rag"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

const (
	defaultPollAfterMS             = 1000
	defaultWaitTimeoutMS           = 12000
	maxWaitTimeoutMS               = 30000
	maxConversationTurns           = 24
	maxAssistantMessageBytes       = 16 * 1024
	maxConcurrentRuns              = 8
	maxRetainedRuns                = 1024
	runRetention                   = 30 * time.Minute
	runExecutionTimeout            = 2 * time.Minute
	conversationPersistenceTimeout = 5 * time.Second
)

const maxRunActivity = 32

var (
	errRequestIDConflict             = errors.New("request_id is already bound to another assistant request")
	errConversationBusy              = errors.New("assistant conversation already has an active request")
	errReadOnlyCreation              = errors.New("read-only can only be set when creating an assistant chat")
	errIncidentInvestigationCreation = errors.New("incident investigation can only be set when creating an assistant chat")
	// ErrConversationIDRequired indicates that a chat operation has no conversation ID.
	ErrConversationIDRequired = errors.New("assistant conversation id is required")
	// ErrChatTitleRequired indicates that a chat title is empty after trimming surrounding whitespace.
	ErrChatTitleRequired = errors.New("assistant chat title is required")
	// ErrChatTitleTooLong indicates that a chat title exceeds the Unicode code point limit.
	ErrChatTitleTooLong = errors.New("assistant chat title is too long")
)

// Service provides assistant chat workflow with start/poll semantics.
type Service struct {
	config Config
	graph  *graph

	ragIndexSubscriber dispatcher.Subscriber

	runsMu   sync.RWMutex
	runs     map[string]*chatRun
	runSlots chan struct{}

	historyMu    sync.Mutex
	historyLocks map[string]chan struct{}

	conversationStorage conversation.Storage
	conversationHistory conversation.HistoryStorage
	artifacts           artifact.Repository
	postmortems         *postmortem.Service

	event        dispatcher.Dispatcher
	chatObserver metrics.Assistant

	tracer trace.Tracer
}

// RAGObserver records RAG indexing and retrieval telemetry.
type RAGObserver = rag.Observer

// NewService creates the assistant service with provider-neutral model dependencies.
func NewService(
	ctx context.Context,
	config Config,
	store ServiceStore,
	embeddingRepository rag.EmbeddingRepository,
	completer llm.Completer,
	embedder llm.Embedder,
	tools ToolExecutor,
	eventDispatcher dispatcher.Dispatcher,
	metrics metrics.Assistant,
) (*Service, error) {
	embeddingModelName := strings.TrimSpace(config.EmbeddingModelName)

	ragIndex := rag.NewIndex()
	restorer := rag.NewIndexRestorer(store, embeddingRepository, embeddingModelName, config.BaseURL, ragIndex, metrics)
	if err := restorer.Restore(ctx); err != nil {
		return nil, err
	}
	retriever := rag.NewRetriever(store, embedder, embeddingModelName, ragIndex, metrics)
	ragSubscriber := rag.NewIndexSubscriber(
		store, embedder, embeddingModelName, config.BaseURL, ragIndex, embeddingRepository, metrics,
	)
	allowedTools := appconfig.NormalizeAssistantToolAllowlist(config.AllowedTools)

	conversationHistory := config.ConversationHistory

	return &Service{
		config: config,
		graph: newGraph(
			config,
			guard.NewInjectionChecker(),
			retriever,
			completer,
			tools,
			allowedTools,
			store,
		),
		ragIndexSubscriber: ragSubscriber,
		runs:               map[string]*chatRun{},
		runSlots:           make(chan struct{}, maxConcurrentRuns),
		historyLocks:       make(map[string]chan struct{}),
		conversationStorage: conversation.NewInMemoryStorage(
			config.ConversationInMemoryTTL,
			maxConversationTurns,
		),
		conversationHistory: conversationHistory,
		artifacts:           config.Artifacts,
		postmortems:         config.Postmortems,
		event:               eventDispatcher,
		chatObserver:        metrics,
		tracer:              otel.Tracer("github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"),
	}, nil
}

// ListArtifacts returns one stable page of durable assistant artifacts.
func (s *Service) ListArtifacts(ctx context.Context, filter artifact.ListFilter) (artifact.Page, error) {
	return s.artifacts.List(ctx, filter)
}

// GeneratePostmortem creates or regenerates a postmortem from one investigated chat.
func (s *Service) GeneratePostmortem(ctx context.Context, sourceChatID string) (postmortem.GenerationResult, error) {
	unlock, err := s.lockChatHistory(ctx, sourceChatID)
	if err != nil {
		return postmortem.GenerationResult{}, err
	}
	defer unlock()
	if s.getActiveRun(sourceChatID) != nil {
		return postmortem.GenerationResult{}, postmortem.ErrChatBusy
	}

	result, err := s.postmortems.Generate(ctx, sourceChatID, postmortem.CurrentInvestigation{})
	if err != nil {
		return postmortem.GenerationResult{}, err
	}
	if cached, ok := s.conversationStorage.Get(sourceChatID); ok {
		s.conversationStorage.Append(sourceChatID, cached.ReadOnly, conversation.Turn{
			Role: "assistant", Content: result.Answer, CreatedAt: result.Postmortem.UpdatedAt,
			Artifacts: []conversation.Artifact{result.Artifact},
		})
	}
	return result, nil
}

// GetPostmortem returns one full saved postmortem.
func (s *Service) GetPostmortem(ctx context.Context, id string) (postmortemmodel.Postmortem, error) {
	return s.postmortems.Get(ctx, id)
}

// SearchPostmortems returns compact saved incident history.
func (s *Service) SearchPostmortems(
	ctx context.Context, filter postmortemmodel.SearchFilter,
) ([]postmortemmodel.Summary, error) {
	return s.postmortems.Search(ctx, filter)
}

// RAGIndexSubscriber returns the subscriber that rebuilds the RAG index from ServiceCatalogUpdated events.
// The module registers it with the Event dispatcher as an external consumer.
func (s *Service) RAGIndexSubscriber() dispatcher.Subscriber {
	return s.ragIndexSubscriber
}

// RAGSemanticFinder exposes semantic/lexical service lookup to target_resolve without pre-turn prompt injection.
func (s *Service) RAGSemanticFinder() tools.SemanticServiceFinder {
	return ragSemanticFinder{retriever: s.graph.retriever}
}

type ragSemanticFinder struct {
	retriever *rag.Retriever
}

func (f ragSemanticFinder) FindServices(
	ctx context.Context, query string,
) ([]servicedomain.Info, conversation.TokenUsage, error) {
	if f.retriever == nil {
		return nil, conversation.TokenUsage{}, nil
	}
	plan, usage, err := f.retriever.Plan(ctx, query)
	tokenUsage := conversation.TokenUsageFromLLM(usage)
	if err != nil {
		return nil, tokenUsage, err
	}
	var services []servicedomain.Info
	switch plan.Branch() {
	case rag.RetrievalPlanBranchSemantic:
		services, err = f.retriever.RetrieveSemantic(plan)
	case rag.RetrievalPlanBranchLexical:
		services, err = f.retriever.RetrieveLexical(plan)
	default:
		return nil, tokenUsage, nil
	}
	return services, tokenUsage, err
}

// Chat handles new assistant requests and polling requests.
func (s *Service) Chat(ctx context.Context, request ChatRequest) ChatResponse {
	ctx, span := s.tracer.Start(ctx, "assistant.Chat")
	defer span.End()

	conversationID := strings.TrimSpace(request.ConversationID)
	requestID := strings.TrimSpace(request.RequestID)
	message := strings.TrimSpace(request.Message)

	if conversationID != "" {
		span.SetAttributes(tracing.GenAIConversationID.String(conversationID))
	}

	waitTimeout := sanitizeWaitTimeout(request.WaitTimeoutMS)

	if requestID != "" && message == "" {
		run := s.getRun(requestID)
		if run == nil {
			return ChatResponse{
				Status:         StatusFailed,
				ConversationID: conversationID,
				RequestID:      requestID,
				ErrorMessage:   s.config.Localizer.Text("chat.unknown_request"),
			}
		}
		if conversationID != "" && conversationID != run.conversationID {
			return ChatResponse{
				Status:         StatusFailed,
				ConversationID: conversationID,
				RequestID:      requestID,
				ErrorMessage:   s.config.Localizer.Text("chat.request_conversation_mismatch"),
			}
		}

		return s.awaitRun(ctx, run, waitTimeout)
	}

	if message == "" {
		return ChatResponse{
			Status:         StatusFailed,
			ConversationID: conversationID,
			RequestID:      requestID,
			ErrorMessage:   s.config.Localizer.Text("chat.message_required"),
		}
	}
	if len(message) > maxAssistantMessageBytes {
		return ChatResponse{
			Status:         StatusFailed,
			ConversationID: conversationID,
			RequestID:      requestID,
			ErrorMessage:   s.config.Localizer.Text("chat.message_too_large"),
		}
	}

	title := strings.TrimSpace(request.Title)
	if utf8.RuneCountInString(title) > conversation.ChatTitleMaxRunes {
		return ChatResponse{
			Status: StatusFailed, ConversationID: conversationID, RequestID: requestID,
			ErrorMessage: s.config.Localizer.Text("http.chat_title_too_long"),
		}
	}

	if requestID == "" {
		requestID = uuid.NewString()
	}

	run, created, readErr := s.getOrCreateRun(
		ctx, requestID, conversationID, message, request.ReadOnly, request.IncidentInvestigation,
	)
	if readErr != nil {
		switch {
		case errors.Is(readErr, errRequestIDConflict):
			return ChatResponse{Status: StatusFailed, ConversationID: conversationID, RequestID: requestID,
				ErrorMessage: s.config.Localizer.Text("chat.request_id_conflict")}
		case errors.Is(readErr, errConversationBusy):
			return ChatResponse{Status: StatusFailed, ConversationID: conversationID, RequestID: requestID,
				ErrorMessage: s.config.Localizer.Text("chat.conversation_busy")}
		case errors.Is(readErr, errReadOnlyCreation):
			return ChatResponse{Status: StatusFailed, ConversationID: conversationID, RequestID: requestID,
				ErrorMessage: s.config.Localizer.Text("chat.read_only_creation")}
		case errors.Is(readErr, errIncidentInvestigationCreation):
			return ChatResponse{Status: StatusFailed, ConversationID: conversationID, RequestID: requestID,
				ErrorMessage: s.config.Localizer.Text("chat.incident_investigation_creation")}
		}
		return ChatResponse{Status: StatusFailed, ConversationID: conversationID, RequestID: requestID,
			ErrorMessage: s.config.Localizer.Text("chat.history_read_failed")}
	}
	span.SetAttributes(tracing.GenAIConversationID.String(run.conversationID))
	if created {
		s.startRun(ctx, run, conversation.SaveOptions{CreatedBy: request.CreatedBy, ReadOnly: run.readOnly, Title: title})
	}

	return s.awaitRun(ctx, run, waitTimeout)
}

// startRun saves the question before generation starts, so the chat survives page reloads and failed replies.
func (s *Service) startRun(ctx context.Context, run *chatRun, options conversation.SaveOptions) {
	select {
	case s.runSlots <- struct{}{}:
	default:
		run.finish(StatusFailed, s.config.Localizer.Text("chat.busy"))
		return
	}

	history, ok := s.prepareRun(ctx, run, options)
	if !ok {
		<-s.runSlots
		return
	}
	if run.newConversation {
		s.chatObserver.RecordChatCreated()
	}

	go func() {
		defer func() { <-s.runSlots }()
		s.runAssistant(context.WithoutCancel(ctx), options, history, run)
	}()
}

// prepareRun rejects prompt injection, then reads model history and saves the question under one chat lock.
func (s *Service) prepareRun(
	ctx context.Context, run *chatRun, options conversation.SaveOptions,
) ([]conversation.Turn, bool) {
	if s.graph.guard.Check(run.message) {
		s.publishPromptRejection(ctx, run.message)
		run.finish(StatusRejected, s.config.Localizer.Text("chat.rejected"))
		return nil, false
	}

	unlock, err := s.lockChatHistory(ctx, run.conversationID)
	if err != nil {
		run.finish(StatusFailed, s.config.Localizer.Text("chat.save_message_failed"))
		return nil, false
	}
	defer unlock()

	history, err := s.getConversation(ctx, run.conversationID)
	if err != nil {
		run.finish(StatusFailed, s.config.Localizer.Text("chat.history_read_failed"))
		return nil, false
	}

	question := conversation.Turn{Role: "user", Content: run.message}
	_, err = s.persistConversation(
		ctx, run.conversationID, options, conversation.TokenUsage{}, question,
	)
	if err != nil {
		run.finish(StatusFailed, s.config.Localizer.Text("chat.save_message_failed"))
		return nil, false
	}
	if run.incidentInvestigation {
		if err = s.markIncidentInvestigation(ctx, run.conversationID); err != nil {
			run.finish(StatusFailed, s.config.Localizer.Text("chat.save_message_failed"))
			return nil, false
		}
	}

	run.markStarted()
	return history, true
}

func (s *Service) runAssistant(
	ctx context.Context, options conversation.SaveOptions, history []conversation.Turn, run *chatRun,
) {
	ctx, span := s.tracer.Start(ctx, "assistant.Run", trace.WithAttributes(
		tracing.GenAIConversationID.String(run.conversationID),
	))
	defer span.End()

	runCtx, cancel := context.WithTimeout(ctx, runExecutionTimeout)
	defer cancel()

	conversationID := run.conversationID
	question := conversation.Turn{Role: "user", Content: run.message}

	run.addActivity(s.config.Localizer.Text("progress.analyze"))
	turn := s.graph.operations.beginTurn(conversationID)
	result, err := s.graph.run(runCtx, turn, history, run.message, run.readOnly, run.addActivity)
	if result.incidentInvestigation {
		if markErr := s.markIncidentInvestigation(ctx, conversationID); markErr != nil {
			// Keep the model context equal to the saved history: the question stays, the lost reply does not.
			s.conversationStorage.Append(conversationID, run.readOnly, question)
			_, _ = s.persistConversation(ctx, conversationID, options, result.usage)
			run.finish(StatusFailed, s.config.Localizer.Text("chat.save_response_failed"))
			return
		}
	}
	if err != nil {
		// The saved question stays in history, so the model sees what the user sees.
		s.conversationStorage.Append(conversationID, run.readOnly, question)
		if errors.Is(err, guard.ErrPromptInjection) {
			rejectedPrompt := run.message
			var promptErr *guard.PromptInjectionError
			if errors.As(err, &promptErr) && strings.TrimSpace(promptErr.Prompt) != "" {
				rejectedPrompt = promptErr.Prompt
			}

			s.publishPromptRejection(runCtx, rejectedPrompt)
			_, _ = s.persistConversation(ctx, conversationID, options, result.usage)
			run.finish(StatusRejected, s.config.Localizer.Text("chat.rejected"))
			return
		}

		_, _ = s.persistConversation(ctx, conversationID, options, result.usage)
		slog.ErrorContext(
			runCtx,
			"[assistant] failed to generate response",
			slog.String("conversation_id", conversationID),
			slog.String("request_id", run.requestID),
			slog.Any("err", err),
		)
		run.finish(StatusFailed, s.config.Localizer.Text("chat.generation_failed"))
		return
	}

	answer := strings.TrimSpace(result.answer)
	if answer == "" {
		answer = s.config.Localizer.Text("chat.no_answer")
	}

	reply := conversation.Turn{
		Role: "assistant", Content: answer, Activity: run.activitySnapshot(), Selection: turn.selection,
		Artifacts: append([]conversation.Artifact(nil), turn.artifacts...),
		ToolCalls: append([]conversation.ToolCall(nil), result.toolCalls...),
	}

	var sequence int
	if result.persistedReplySequence != nil {
		sequence = *result.persistedReplySequence
		// The postmortem application service already saved this exact reply and artifact atomically.
		reply.Activity = nil
		reply.ToolCalls = postmortemReplyToolCalls(result.toolCalls)
		_, _ = s.persistConversation(ctx, conversationID, options, result.usage)
	} else {
		unlock, lockErr := s.lockChatHistory(ctx, conversationID)
		if lockErr == nil {
			defer unlock()
			sequence, err = s.persistConversation(ctx, conversationID, options, result.usage, reply)
		} else {
			err = lockErr
		}
		if err != nil {
			// Keep the model context equal to the saved history: the question stays, the lost reply does not.
			s.conversationStorage.Append(conversationID, run.readOnly, question)
			run.finish(StatusFailed, s.config.Localizer.Text("chat.save_response_failed"))
			return
		}
	}
	turn.publish()
	s.conversationStorage.Append(conversationID, run.readOnly, question, reply)

	var answerSequence *int
	if sequence >= 0 {
		answerSequence = &sequence
	}
	run.complete(answer, answerSequence, turn.selection, turn.artifacts, turn.blocked)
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
	options conversation.SaveOptions,
	usage conversation.TokenUsage,
	turns ...conversation.Turn,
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

func (s *Service) awaitRun(ctx context.Context, run *chatRun, waitTimeout time.Duration) ChatResponse {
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

func (s *Service) getRun(requestID string) *chatRun {
	s.runsMu.RLock()
	defer s.runsMu.RUnlock()

	return s.runs[requestID]
}

func (s *Service) getOrCreateRun(
	ctx context.Context,
	requestID,
	conversationID,
	message string,
	readOnly bool,
	incidentInvestigation bool,
) (*chatRun, bool, error) {
	s.runsMu.Lock()
	defer s.runsMu.Unlock()

	s.pruneRunsLocked()

	if existing := s.runs[requestID]; existing != nil {
		if (conversationID != "" && existing.conversationID != conversationID) ||
			existing.message != message || existing.requestedReadOnly != readOnly ||
			existing.requestedIncidentInvestigation != incidentInvestigation {
			return nil, false, errRequestIDConflict
		}
		return existing, false, nil
	}
	run, err := s.newRunLocked(ctx, requestID, conversationID, message, readOnly, incidentInvestigation)
	if err != nil {
		return nil, false, err
	}
	s.makeRoomForRunLocked()
	s.runs[requestID] = run
	return run, true, nil
}

func (s *Service) newRunLocked(
	ctx context.Context, requestID, conversationID, message string, readOnly, incidentInvestigation bool,
) (*chatRun, error) {
	if conversationID == "" {
		run := newChatRun(requestID, uuid.NewString(), message, true, readOnly)
		run.incidentInvestigation = incidentInvestigation
		run.requestedIncidentInvestigation = incidentInvestigation
		return run, nil
	}
	if s.activeRunLocked(conversationID) != nil {
		return nil, errConversationBusy
	}
	storedMode, found, err := s.conversationModeLocked(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if found && readOnly && !storedMode {
		return nil, errReadOnlyCreation
	}
	if found && incidentInvestigation {
		return nil, errIncidentInvestigationCreation
	}
	run := newChatRun(requestID, conversationID, message, !found, readOnly)
	run.incidentInvestigation = incidentInvestigation
	run.requestedIncidentInvestigation = incidentInvestigation
	if found {
		run.readOnly = storedMode
	}
	return run, nil
}

func (s *Service) conversationModeLocked(ctx context.Context, id string) (bool, bool, error) {
	for _, run := range s.runs {
		if run.conversationID == id && run.isStarted() {
			return run.readOnly, true, nil
		}
	}
	if s.conversationHistory != nil {
		chat, found, err := s.conversationHistory.ReadChatMetadata(ctx, id)
		return chat.ReadOnly, found, err
	}
	cached, found := s.conversationStorage.Get(id)
	return cached.ReadOnly, found, nil
}

// activeRunLocked returns the unfinished run of a conversation. Only one run per conversation can be active.
func (s *Service) activeRunLocked(conversationID string) *chatRun {
	for _, run := range s.runs {
		if run.conversationID == conversationID && !run.isFinished() {
			return run
		}
	}
	return nil
}

// getStartedRun returns the active run whose question is already saved.
func (s *Service) getStartedRun(conversationID string) *chatRun {
	s.runsMu.RLock()
	defer s.runsMu.RUnlock()

	run := s.activeRunLocked(conversationID)
	if run == nil || !run.isStarted() {
		return nil
	}
	return run
}

func (s *Service) getActiveRun(conversationID string) *chatRun {
	s.runsMu.RLock()
	defer s.runsMu.RUnlock()
	return s.activeRunLocked(conversationID)
}

func (s *Service) pruneRunsLocked() {
	cutoff := time.Now().Add(-runRetention)
	for requestID, run := range s.runs {
		if !run.isFinished() {
			continue
		}
		if run.finishedAt.Before(cutoff) {
			delete(s.runs, requestID)
		}
	}
}

func (s *Service) makeRoomForRunLocked() {
	if len(s.runs) < maxRetainedRuns {
		return
	}

	type finishedRun struct {
		requestID  string
		finishedAt time.Time
	}
	finished := make([]finishedRun, 0, len(s.runs))
	for requestID, run := range s.runs {
		if run.isFinished() {
			finished = append(finished, finishedRun{requestID: requestID, finishedAt: run.finishedAt})
		}
	}
	sort.Slice(finished, func(left, right int) bool {
		return finished[left].finishedAt.Before(finished[right].finishedAt)
	})
	for _, candidate := range finished {
		if len(s.runs) < maxRetainedRuns {
			break
		}
		delete(s.runs, candidate.requestID)
	}
}

func (s *Service) getConversation(ctx context.Context, conversationID string) ([]conversation.Turn, error) {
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

	s.conversationStorage.Append(conversationID, persisted.ReadOnly, persisted.Turns...)
	conversationData, ok = s.conversationStorage.Get(conversationID)
	if !ok {
		return nil, nil
	}

	return conversationData.Turns, nil
}

// ListChats returns persisted chats ordered by latest activity.
func (s *Service) ListChats(ctx context.Context) ([]ChatSummary, error) {
	if s.conversationHistory == nil {
		return []ChatSummary{}, nil
	}

	chats, err := s.conversationHistory.ReadChats(ctx)
	if err != nil {
		return nil, err
	}

	result := make([]ChatSummary, 0, len(chats))
	for _, chat := range chats {
		result = append(result, ChatSummary{
			ID: chat.ID, Title: chat.Title, CreatedAt: chat.CreatedAt, UpdatedAt: chat.UpdatedAt,
			Unread: chat.Unread, ReadOnly: chat.ReadOnly, IncidentInvestigation: chat.IncidentInvestigation,
			Usage: chat.Usage, PrimaryArtifact: chat.PrimaryArtifact,
		})
	}
	return result, nil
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
		return "", false, ErrConversationIDRequired
	}

	normalizedTitle := strings.TrimSpace(title)
	if normalizedTitle == "" {
		return "", false, ErrChatTitleRequired
	}
	if utf8.RuneCountInString(normalizedTitle) > conversation.ChatTitleMaxRunes {
		return "", false, ErrChatTitleTooLong
	}
	if s.conversationHistory == nil {
		return normalizedTitle, false, nil
	}

	unlock, err := s.lockChatHistory(ctx, id)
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
func (s *Service) GetUsage(ctx context.Context, from, to time.Time, interval UsageInterval) ([]UsageBucket, error) {
	if s.conversationHistory == nil {
		return []UsageBucket{}, nil
	}
	return s.conversationHistory.ReadUsage(ctx, from, to, interval)
}

// lockChatHistory serializes a history snapshot with publishing a saved question or reply
// for the same conversation. Idle chats retain no lock.
func (s *Service) lockChatHistory(ctx context.Context, id string) (func(), error) {
	for {
		s.historyMu.Lock()
		held := s.historyLocks[id]
		if held == nil {
			done := make(chan struct{})
			s.historyLocks[id] = done
			s.historyMu.Unlock()
			return func() {
				s.historyMu.Lock()
				delete(s.historyLocks, id)
				close(done)
				s.historyMu.Unlock()
			}, nil
		}
		s.historyMu.Unlock()
		select {
		case <-held:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// GetChat returns one persisted chat with messages.
func (s *Service) GetChat(ctx context.Context, id string) (ChatHistory, bool, error) {
	if s.conversationHistory == nil {
		return ChatHistory{}, false, nil
	}

	unlock, err := s.lockChatHistory(ctx, id)
	if err != nil {
		return ChatHistory{}, false, err
	}
	defer unlock()

	chat, ok, err := s.conversationHistory.ReadChat(ctx, id)
	if err != nil || !ok {
		return ChatHistory{}, ok, err
	}
	active := s.getStartedRun(id)

	messages := make([]ChatMessage, 0, len(chat.Turns))
	for _, turn := range chat.Turns {
		messages = append(messages, ChatMessage{
			Sequence: turn.Sequence, CreatedAt: turn.CreatedAt, Role: turn.Role, Content: turn.Content,
			Activity: append([]string(nil), turn.Activity...), Selection: turn.Selection,
			Artifacts: append([]Artifact(nil), turn.Artifacts...),
		})
	}

	history := ChatHistory{
		ID: chat.ID, Title: chat.Title, CreatedAt: chat.CreatedAt, UpdatedAt: chat.UpdatedAt,
		Unread: chat.Unread, ReadOnly: chat.ReadOnly, IncidentInvestigation: chat.IncidentInvestigation,
		Usage: chat.Usage, Messages: messages,
	}
	if active != nil {
		history.ActiveRequest = &ActiveChatRequest{RequestID: active.requestID, Activity: active.activitySnapshot()}
	}
	return history, true, nil
}

func sanitizeWaitTimeout(timeoutMS int) time.Duration {
	if timeoutMS <= 0 {
		timeoutMS = defaultWaitTimeoutMS
	}
	if timeoutMS > maxWaitTimeoutMS {
		timeoutMS = maxWaitTimeoutMS
	}

	return time.Duration(timeoutMS) * time.Millisecond
}

type chatRun struct {
	requestID                      string
	conversationID                 string
	message                        string
	newConversation                bool
	readOnly                       bool
	requestedReadOnly              bool
	incidentInvestigation          bool
	requestedIncidentInvestigation bool

	done chan struct{}

	mu         sync.RWMutex
	status     Status
	started    bool
	answer     string
	sequence   *int
	error      string
	finishedAt time.Time
	activity   []string
	selection  *Selection
	artifacts  []Artifact
	blocked    *blockedOperation
}

func newChatRun(requestID, conversationID, message string, newConversation, readOnly bool) *chatRun {
	return &chatRun{
		requestID:         requestID,
		conversationID:    conversationID,
		message:           message,
		newConversation:   newConversation,
		readOnly:          readOnly,
		requestedReadOnly: readOnly,
		done:              make(chan struct{}),
		status:            StatusInProgress,
	}
}

// markStarted records that the question was accepted and saved, so a new conversation ID can be exposed.
func (r *chatRun) markStarted() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.started = true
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

	return r.status != StatusInProgress
}

func (r *chatRun) finish(
	status Status,
	errorMessage string,
) {
	r.finishResult(status, "", errorMessage, nil, nil, nil, nil)
}

func (r *chatRun) complete(
	answer string,
	sequence *int,
	selection *Selection,
	artifacts []Artifact,
	blocked *blockedOperation,
) {
	r.finishResult(StatusCompleted, answer, "", sequence, selection, artifacts, blocked)
}

func (r *chatRun) finishResult(
	status Status,
	answer string,
	errorMessage string,
	sequence *int,
	selection *Selection,
	artifacts []Artifact,
	blocked *blockedOperation,
) {
	r.mu.Lock()
	if r.status != StatusInProgress {
		r.mu.Unlock()
		return
	}

	r.status = status
	r.answer = strings.TrimSpace(answer)
	r.sequence = sequence
	r.selection = selection
	r.artifacts = append([]Artifact(nil), artifacts...)
	if blocked != nil {
		blockedCopy := *blocked
		r.blocked = &blockedCopy
	}
	r.error = strings.TrimSpace(errorMessage)
	r.finishedAt = time.Now()
	r.mu.Unlock()

	close(r.done)
}

func (r *chatRun) snapshot() ChatResponse {
	r.mu.RLock()
	defer r.mu.RUnlock()

	conversationID := r.conversationID
	readOnly := new(r.readOnly)
	if r.newConversation && !r.started {
		// The conversation was never saved, so clients must not open it.
		conversationID = ""
		readOnly = nil
	}
	response := ChatResponse{
		Status:         r.status,
		ConversationID: conversationID,
		RequestID:      r.requestID,
		ReadOnly:       readOnly,
		Answer:         r.answer,
		AnswerSequence: r.sequence,
		ErrorMessage:   r.error,
		Activity:       append([]string(nil), r.activity...),
		Selection:      r.selection,
		Artifacts:      append([]Artifact(nil), r.artifacts...),
	}
	if r.blocked != nil {
		response.Outcome = ChatOutcomeOperationBlocked
		response.Restriction = r.blocked.restriction
		response.Operation = string(r.blocked.operation)
	}
	return response
}
func (s *Service) publishPromptRejection(ctx context.Context, prompt string) {
	err := s.event.Publish(ctx, &events.AssistantPromptInjectionDetected{
		Prompt: strings.TrimSpace(prompt), Detector: events.AssistantPromptInjectionDetectorRegexp,
	})
	if err != nil {
		slog.ErrorContext(ctx, "persist prompt rejection event", "err", err)
	}
}

func postmortemReplyToolCalls(calls []conversation.ToolCall) []conversation.ToolCall {
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if call.Name == string(appconfig.AssistantToolNamePostmortemGenerate) && call.Error == "" {
			return append([]conversation.ToolCall(nil), calls[:index]...)
		}
	}
	return nil
}
