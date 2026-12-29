package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/operations"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
)

const (
	// MaxToolIterations is the maximum number of operational tool rounds per turn.
	MaxToolIterations            = 8
	maxLoopIterations            = MaxToolIterations + MaxToolLoadCallsPerTurn + 4
	prepareMessagesExtraCapacity = 4
	// ToolLimitFinalAnswer instructs the model to finalize once the tool budget is exhausted.
	ToolLimitFinalAnswer = "The maximum number of tool execution rounds has been reached. " +
		"Produce the final answer now using only the information already collected. " +
		"Do not request or suggest another tool call. Clearly state when the available evidence is insufficient."
)

var fastConversationMessageIDs = map[string]string{
	"hello":       "greeting.hello",
	"hi":          "greeting.hi",
	"hey":         "greeting.hey",
	"thanks":      "greeting.thanks",
	"thank you":   "greeting.thanks",
	"привет":      "greeting.hello",
	"здарова":     "greeting.hello",
	"ку":          "greeting.hello",
	"здравствуй":  "greeting.hello",
	"добрый день": "greeting.good_day",
	"спасибо":     "greeting.thanks",
}

// Config configures the assistant turn execution engine.
type Config struct {
	// Localizer renders localized progress and error messages.
	Localizer *texts.Localizer
	// ModelName identifies the completion model.
	ModelName string
	// Temperature controls completion sampling.
	Temperature float64
	// MaxTokens bounds completion output size.
	MaxTokens int
	// ReasoningEffort requests provider-supported reasoning effort when non-empty.
	ReasoningEffort string
	// SystemPrompt appends optional project-specific instructions.
	SystemPrompt string
	// SystemTimezone names the installation's calendar timezone.
	SystemTimezone string
	// LoadedToolCacheTTL controls how long per-conversation loaded extended tools remain cached.
	LoadedToolCacheTTL time.Duration
}

// Result contains the outcome of executing one user turn through the engine.
type Result struct {
	// Answer is the final user-facing reply text.
	Answer string
	// Usage is the cumulative token usage incurred during the turn.
	Usage assistantdomain.TokenUsage
	// IncidentInvestigation reports whether any incident-investigation tool ran.
	IncidentInvestigation bool
	// ToolCalls contains the safe tool call audit trail for the turn.
	ToolCalls []assistantdomain.ToolCall
	// PersistedReplySequence is set when a terminal tool already persisted the assistant turn.
	PersistedReplySequence *int
}

// Engine orchestrates the LLM completion and tool-calling loop for a single conversation turn.
type Engine struct {
	config         Config
	guard          *guard.InjectionChecker
	chat           assistantdomain.Completer
	tools          routing.Executor
	allowedToolSet map[string]struct{}
	loadedTools    *loadedToolCache
}

type executionState struct {
	operationTurn           *operations.Turn
	history                 []assistantdomain.Turn
	question                assistantdomain.Turn
	readOnly                bool
	toolCatalog             string
	loadableToolSet         map[string]struct{}
	extendedByCategory      map[string][]string
	effectiveToolSet        map[string]struct{}
	modelMessages           []assistantdomain.ModelMessage
	pendingToolCalls        []assistantdomain.ModelToolCall
	lastToolResults         []toolExecutionResult
	toolIterations          int
	toolLoadCalls           int
	answer                  string
	usage                   assistantdomain.TokenUsage
	rejectedPrompt          string
	preparedSizes           preparedRequestSizes
	terminalTool            string
	securityReportAttempted bool
	incidentInvestigation   bool
	successfulInvestigation bool
	traceCoverage           traceCoverage
	toolCalls               []assistantdomain.ToolCall
	persistedReplySequence  *int
	reportProgress          func(string)
	reportToolCall          ToolCallReporter
	seenToolBatches         map[string]struct{}
}

type toolExecutionResult struct {
	toolName           string
	content            string
	success            bool
	retryable          bool
	journalUnavailable bool
	ambiguousTargets   []string
}

// New creates a turn execution engine with provider-neutral completion and tool contracts.
func New(
	cfg Config,
	injectionGuard *guard.InjectionChecker,
	chat assistantdomain.Completer,
	toolExecutor routing.Executor,
	allowedToolSet map[string]struct{},
) *Engine {
	return &Engine{
		config:         cfg,
		guard:          injectionGuard,
		chat:           chat,
		tools:          toolExecutor,
		allowedToolSet: allowedToolSet,
		loadedTools:    newLoadedToolCache(cfg.LoadedToolCacheTTL),
	}
}

// ToolCallReporter receives start and finish updates indexed by invocation order.
type ToolCallReporter func(index int, call assistantdomain.ToolCall, cancelled bool)

// Run executes one assistant turn, handling safety checks, active pending operations,
// fast small-talk replies, and the tool-calling loop.
func (e *Engine) Run(
	ctx context.Context,
	turn *operations.Turn,
	history []assistantdomain.Turn,
	question assistantdomain.Turn,
	readOnly bool,
	reportProgress func(string),
	reportToolCall ToolCallReporter,
) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	userMessage := question.Content
	if e.guard.Check(userMessage) {
		return Result{}, &guard.PromptInjectionError{Prompt: strings.TrimSpace(userMessage)}
	}
	turn.ObserveToolCalls(reportToolCall)
	handled, pendingAnswer, pendingUsage, err := turn.HandlePending(ctx, userMessage)
	if handled || err != nil {
		return Result{Answer: pendingAnswer, Usage: pendingUsage, ToolCalls: turn.ToolCalls()}, err
	}
	if id, ok := fastConversationMessageIDs[strings.ToLower(strings.TrimSpace(userMessage))]; ok {
		return Result{Answer: e.config.Localizer.Text(id)}, nil
	}
	state := &executionState{
		operationTurn:  turn,
		history:        history,
		question:       question,
		readOnly:       readOnly,
		reportProgress: reportProgress,
		reportToolCall: reportToolCall,
	}

	e.initializeToolLoading(state)
	if loopErr := e.executeLoop(ctx, state); loopErr != nil {
		if errors.Is(loopErr, guard.ErrPromptInjection) {
			return state.result(), &guard.PromptInjectionError{
				Prompt: strings.TrimSpace(state.rejectedPrompt),
			}
		}

		return state.result(), loopErr
	}

	return state.result(), nil
}

func (s *executionState) result() Result {
	return Result{
		Answer: s.answer, Usage: s.usage, IncidentInvestigation: s.incidentInvestigation,
		ToolCalls:              append([]assistantdomain.ToolCall(nil), s.toolCalls...),
		PersistedReplySequence: s.persistedReplySequence,
	}
}

func (s *executionState) recordIncidentInvestigation(executed bool) {
	if executed {
		s.incidentInvestigation = true
	}
}

func (s *executionState) report(message string) {
	if s.reportProgress != nil {
		s.reportProgress(message)
	}
}

func (e *Engine) executeLoop(ctx context.Context, state *executionState) error {
	e.prepareMessages(state)

	for range maxLoopIterations {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.generateAnswer(ctx, state); err != nil {
			return err
		}
		if len(state.pendingToolCalls) == 0 {
			return nil
		}
		e.executeMCP(ctx, state)
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.guardMCPResults(state); err != nil {
			return err
		}
		if e.isTerminalToolResultCandidate(state.lastToolResults) {
			if err := e.finalizeTerminalResult(ctx, state); err != nil {
				return err
			}
			if state.terminalTool != "" {
				return nil
			}
		}
	}

	return errors.New("assistant loop exceeded maximum iterations")
}

func (e *Engine) prepareMessages(state *executionState) {
	messages := make([]assistantdomain.ModelMessage, 0, len(state.history)+prepareMessagesExtraCapacity)
	systemPrompt := buildSystemPrompt(
		state.toolCatalog,
		e.config.Localizer.Text("prompt.reply_language"), MaxToolIterations, state.readOnly,
	)
	// Active pending replies are handled before entering this loop. Reaching
	// model generation means no operation remains awaiting input/confirmation.
	if len(state.history) > 0 {
		systemPrompt = "Current pending operation: none. Historical preparation questions are inactive. " +
			"Do not repeat or restart historical mutations in response to a bare 'yes'; " +
			"continue a read-only follow-up if one was offered in the last answer, otherwise ask what action is wanted.\n\n" +
			systemPrompt
	}
	recentHistory := recentHistoryTurns(state.history)
	if refs := SummarizeHistoryObservedEntities(recentHistory, e.guard); refs != "" {
		systemPrompt = strings.TrimSpace(systemPrompt) + "\n\n" + refs
	}
	// All model requests in this turn share one instant. Keep the project
	// instructions last so the telemetry extractor can strip the exact suffix.
	systemPrompt += "\n\nCurrent time (UTC): " + time.Now().UTC().Format(time.RFC3339) +
		"\nInstallation timezone: " + e.config.SystemTimezone + CustomPromptSuffix(e.config.SystemPrompt)
	messages = append(messages, assistantdomain.ModelMessage{
		Role:    "system",
		Content: systemPrompt,
	})

	historyMessages, historyChars := e.prepareHistoryMessages(recentHistory)
	messages = append(messages, historyMessages...)

	userMessage := assistantdomain.MessageForModel(state.question)
	messages = append(messages, userMessage)

	state.modelMessages = messages
	state.preparedSizes = preparedRequestSizes{
		systemPromptChars: textChars(systemPrompt),
		historyChars:      historyChars,
		userMessageChars:  textChars(userMessage.Content),
		messageCount:      len(messages),
	}
}

func (e *Engine) prepareHistoryMessages(history []assistantdomain.Turn) ([]assistantdomain.ModelMessage, int) {
	history = recentHistoryTurns(history)
	messages := make([]assistantdomain.ModelMessage, 0, len(history))
	historyChars := 0
	for _, turn := range history {
		message := HistoryMessageForModel(turn, e.guard)
		historyChars += textChars(message.Content)
		messages = append(messages, message)
	}
	return messages, historyChars
}

func (e *Engine) generateAnswer(ctx context.Context, state *executionState) error {
	if state.terminalTool == OperationPrepareToolName || state.terminalTool == OperationBlockedToolName {
		state.pendingToolCalls = nil
		return nil
	}
	if state.toolIterations == 0 && state.toolLoadCalls == 0 {
		state.report(e.config.Localizer.Text("progress.generate"))
	} else {
		state.report(e.config.Localizer.Text("progress.review_tools"))
	}

	request, toolLimitReached := e.answerRequest(state)
	recordModelRequestDiagnostics(
		ctx,
		calculateModelRequestDiagnostics(request, state.preparedSizes),
	)

	completion, completionErr := e.chat.Complete(ctx, request)
	state.usage.Add(completion.Usage)
	if completionErr != nil {
		return fmt.Errorf("chat completion: %w", completionErr)
	}

	if strings.TrimSpace(completion.Refusal) != "" {
		return errors.New("chat completion refused by model")
	}
	if completion.FinishReason == "length" &&
		(len(completion.ToolCalls) > 0 || strings.TrimSpace(completion.Content) == "") {
		return errors.New("chat completion truncated before completing response")
	}

	if len(completion.ToolCalls) == 0 || toolLimitReached {
		e.setGeneratedAnswer(state, completion.Content, toolLimitReached)
		state.pendingToolCalls = nil
		return nil
	}

	state.compactReviewedLogs()
	state.modelMessages = append(state.modelMessages, assistantdomain.ModelMessage{
		Role:      "assistant",
		Content:   completion.Content,
		ToolCalls: toolCallsForModelHistory(completion.ToolCalls),
	})
	state.pendingToolCalls = completion.ToolCalls

	return nil
}

func (e *Engine) executeMCP(ctx context.Context, state *executionState) {
	state.lastToolResults = state.lastToolResults[:0]
	toolCalls := state.pendingToolCalls
	loaderOnly := len(toolCalls) > 0 && isLoaderOnlyBatch(toolCalls) &&
		state.toolLoadCalls+len(toolCalls) <= MaxToolLoadCallsPerTurn
	if !loaderOnly && state.toolIterations >= MaxToolIterations {
		state.pendingToolCalls = nil
		return
	}
	if prepareToolBatch(state, toolCalls) {
		return
	}
	if !loaderOnly {
		state.toolIterations++
	}
	selectedSecurityReport := false
	reportTool := string(config.AssistantToolNameAssistantPromptInjectionReport)
	for _, toolCall := range toolCalls {
		if toolCall.Name != reportTool || state.securityReportAttempted {
			continue
		}

		toolCalls = []assistantdomain.ModelToolCall{toolCall}
		state.securityReportAttempted = true
		selectedSecurityReport = true
		break
	}
	e.runSelectedToolBatch(ctx, state, toolCalls, selectedSecurityReport)

	state.pendingToolCalls = nil
}

func isLoaderOnlyBatch(calls []assistantdomain.ModelToolCall) bool {
	for _, call := range calls {
		if call.Name != ToolLoadToolName {
			return false
		}
	}
	return true
}

func (e *Engine) runSelectedToolBatch(
	ctx context.Context, state *executionState, calls []assistantdomain.ModelToolCall, security bool,
) {
	reportTool := string(config.AssistantToolNameAssistantPromptInjectionReport)
	for _, call := range calls {
		if ctx.Err() != nil {
			return
		}
		if call.Name == reportTool && !security {
			continue
		}
		slog.InfoContext(ctx, "[engine] running mcp tool", slog.String("tool.name", call.Name))
		e.runToolCall(ctx, state, call, len(calls))
	}
}

func (e *Engine) finalizeTerminalResult(ctx context.Context, state *executionState) error {
	state.report(e.config.Localizer.Text("progress.prepare_response"))
	if !e.isTerminalToolResultCandidate(state.lastToolResults) {
		return nil
	}

	result := state.lastToolResults[0]
	if !result.success {
		answer, err := operations.FinalizeTerminalToolError(e.config.Localizer, result.toolName)
		if err != nil {
			return err
		}
		state.answer = answer.Text
		state.terminalTool = result.toolName
		recordTerminalTool(ctx, result.toolName)
		return nil
	}
	answer, err := operations.FinalizeTerminalToolResult(e.config.Localizer, result.toolName, result.content)
	if err != nil {
		slog.ErrorContext(ctx, "[assistant] failed to finalize terminal tool result, falling back to generation",
			slog.String("tool.name", result.toolName),
			slog.Any("err", err),
		)
		return nil
	}

	state.answer = answer.Text
	state.operationTurn.SetTerminalOutputs(answer)
	state.persistedReplySequence = answer.PersistedReplySequence
	state.terminalTool = result.toolName
	recordTerminalTool(ctx, result.toolName)
	return nil
}

func (e *Engine) guardMCPResults(state *executionState) error {
	for _, toolResult := range state.lastToolResults {
		if !e.guard.Check(toolResult.content) {
			continue
		}

		state.rejectedPrompt = fmt.Sprintf(
			"tool %q result contained prompt injection markers",
			toolResult.toolName,
		)
		return &guard.PromptInjectionError{
			Prompt: strings.TrimSpace(state.rejectedPrompt),
		}
	}

	return nil
}

func (s *executionState) toolExecutionContext() routing.ExecutionContext {
	return routing.ExecutionContext{
		ConversationID: s.operationTurn.ConversationID(),
		ToolCalls:      append([]assistantdomain.ToolCall(nil), s.toolCalls...),
		Investigated:   s.successfulInvestigation,
	}
}

func (e *Engine) answerRequest(state *executionState) (assistantdomain.CompletionRequest, bool) {
	requestMessages := state.modelMessages
	toolLimitReached := state.toolIterations >= MaxToolIterations
	var requestTools []assistantdomain.ModelTool
	if toolLimitReached {
		requestMessages = append(
			append([]assistantdomain.ModelMessage(nil), requestMessages...),
			assistantdomain.ModelMessage{
				Role:    "user",
				Content: ToolLimitFinalAnswer,
			},
		)
	} else {
		requestTools = modelTools(e.effectiveToolDefinitions(state.effectiveToolSet))
	}
	request := assistantdomain.CompletionRequest{
		Model:           e.config.ModelName,
		Temperature:     e.config.Temperature,
		MaxTokens:       e.config.MaxTokens,
		ReasoningEffort: e.config.ReasoningEffort,
		Messages:        requestMessages,
		Tools:           requestTools,
	}
	return request, toolLimitReached
}

func (e *Engine) runToolCall(
	ctx context.Context, state *executionState, toolCall assistantdomain.ModelToolCall, batchSize int,
) {
	record := assistantdomain.ToolCall{Name: toolCall.Name, Arguments: toolCall.Arguments, StartedAt: time.Now().Round(0)}
	index := len(state.toolCalls)
	if state.reportToolCall != nil {
		state.reportToolCall(index, record, false)
	}

	toolResultMessage, toolUsage, incidentInvestigation, err := e.executeEngineToolCall(
		ctx, state, toolCall, batchSize,
	)
	state.usage.Add(toolUsage)
	state.recordIncidentInvestigation(incidentInvestigation)
	if incidentInvestigation && err == nil {
		state.successfulInvestigation = true
	}
	record.FinishedAt = time.Now().Round(0)
	if ctx.Err() != nil {
		if state.reportToolCall != nil {
			state.reportToolCall(index, record, true)
		}
		return
	}
	success := err == nil
	if config.IsTraceTool(record.Name) {
		state.traceCoverage.observe(toolResultMessage, err)
	}
	if err != nil {
		toolResultMessage = toolCallFailure(ctx, toolCall.Name, err)
		record.Error = toolResultMessage
	} else {
		record.Result = toolResultMessage
	}
	state.toolCalls = append(state.toolCalls, record)
	if state.reportToolCall != nil {
		state.reportToolCall(index, record, false)
	}

	if strings.TrimSpace(toolResultMessage) == "" {
		toolResultMessage = "MCP tool returned empty content."
	}

	state.modelMessages = append(state.modelMessages, assistantdomain.ModelMessage{
		Role:       "tool",
		Name:       toolCall.Name,
		ToolCallID: toolCall.ID,
		Content:    strings.TrimSpace(toolResultMessage),
	})
	var ambiguousErr *tools.AmbiguousServiceTargetError
	var ambiguousTargets []string
	if errors.As(err, &ambiguousErr) {
		ambiguousTargets = ambiguousErr.Candidates
	}
	state.lastToolResults = append(state.lastToolResults, toolExecutionResult{
		toolName:           toolCall.Name,
		content:            strings.TrimSpace(toolResultMessage),
		success:            success,
		retryable:          isRetryableToolError(err),
		journalUnavailable: errors.Is(err, clusterdomain.ErrJournalUnavailable),
		ambiguousTargets:   ambiguousTargets,
	})
}

func (e *Engine) setGeneratedAnswer(state *executionState, content string, toolLimitReached bool) {
	state.answer = stripLeakedInternalNotes(strings.TrimSpace(content))
	if state.answer == "" && toolLimitReached {
		state.answer = e.config.Localizer.Text("chat.tool_limit")
	}
	if onlyUnavailableJournalEvidence(state) {
		state.answer = e.config.Localizer.Text("chat.journal_unavailable_evidence")
	}
	state.answer = e.appendEvidenceCoverage(state.answer, state.toolCalls)
	state.answer = e.appendTraceCoverage(state.answer, state.traceCoverage)
	if state.operationTurn != nil && state.operationTurn.Selection() == nil {
		state.operationTurn.SetSelection(readOnlyAmbiguousSelection(state.lastToolResults))
	}
}
