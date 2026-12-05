package assistant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
)

// routingEvalCompleter records provider-neutral measurements without logging
// request/response content or authentication material.
type routingEvalCompleter struct {
	delegate   llm.Completer
	mu         sync.Mutex
	budgetPath string
}

func newRoutingEvalCompleter(delegate llm.Completer, dataDir string) *routingEvalCompleter {
	return &routingEvalCompleter{delegate: delegate, budgetPath: filepath.Join(dataDir, routingEvalBudgetFileName)}
}

func (c *routingEvalCompleter) Complete(
	ctx context.Context,
	request llm.CompletionRequest,
) (llm.CompletionResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	budget, err := readRoutingEvalBudget(c.budgetPath)
	if err != nil {
		return llm.CompletionResponse{}, fmt.Errorf("read routing evaluation budget: %w", err)
	}
	reserved, inputReservation, err := budget.reserve(request)
	if err != nil {
		return llm.CompletionResponse{}, err
	}
	if err = reserved.save(c.budgetPath); err != nil {
		return llm.CompletionResponse{}, err
	}
	sequence := reserved.Calls
	startedAt := time.Now()
	response, err := c.delegate.Complete(ctx, request)
	if response.Usage.InputTokens > 0 {
		reserved.add(response.Usage.InputTokens-inputReservation, response.Usage.OutputTokens-int64(request.MaxTokens))
	}
	if saveErr := reserved.save(c.budgetPath); saveErr != nil {
		return response, fmt.Errorf("persist routing evaluation usage: %w", saveErr)
	}

	toolNames := make([]string, 0, len(response.ToolCalls))
	for _, call := range response.ToolCalls {
		toolNames = append(toolNames, call.Name)
	}
	attributes := []any{
		slog.Int("sequence", sequence),
		slog.String("model", request.Model),
		slog.String("phase", "b14"),
		slog.String("finish_reason", response.FinishReason),
		slog.Int64("budget_input_tokens", reserved.InputTokens),
		slog.Int64("budget_output_tokens", reserved.OutputTokens),
		slog.Float64("budget_estimated_usd", reserved.EstimatedUSD),
		slog.Int("messages", len(request.Messages)),
		slog.Int("tool_definitions", len(request.Tools)),
		slog.Bool("structured_output", request.StructuredOutput != nil),
		slog.Int64("input_tokens", response.Usage.InputTokens),
		slog.Int64("output_tokens", response.Usage.OutputTokens),
		slog.Int64("total_tokens", response.Usage.TotalTokens),
		slog.Duration("duration", time.Since(startedAt)),
		slog.Any("tool_calls", toolNames),
		slog.Bool("failed", err != nil),
	}
	if err != nil {
		attributes = append(attributes, slog.String("error", err.Error()))
	}
	slog.InfoContext(ctx, "[routing-eval] completion", attributes...)
	return response, err
}

// routingEvalDisabledEmbedder keeps the experiment on the existing lexical
// fallback without sending an embeddings request to the completion provider.
type routingEvalDisabledEmbedder struct{}

func (routingEvalDisabledEmbedder) Embed(
	context.Context,
	string,
	[]string,
) ([][]float64, llm.Usage, error) {
	return nil, llm.Usage{}, errors.New("routing evaluation semantic embeddings are disabled")
}
