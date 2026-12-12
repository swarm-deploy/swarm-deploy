package llmprovider

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/shared"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
)

const (
	defaultOpenAIRequestTimeout = 60 * time.Second
	roleAssistant               = "assistant"
)

// OpenAI calls OpenAI-compatible chat completion and embedding endpoints.
type OpenAI struct {
	client openai.Client
}

var _ domain.Completer = (*OpenAI)(nil)
var _ domain.Embedder = (*OpenAI)(nil)

// NewOpenAI configures the provider client. The exact custom prompt suffix is omitted from traces.
func NewOpenAI(baseURL, token, organizationID, customPromptSuffix string) *OpenAI {
	baseURL = strings.TrimSpace(baseURL)
	token = strings.TrimSpace(token)
	organizationID = strings.TrimSpace(organizationID)

	options := []option.RequestOption{
		option.WithAPIKey(token),
		option.WithRequestTimeout(defaultOpenAIRequestTimeout),
	}
	if baseURL != "" {
		options = append(options, option.WithBaseURL(baseURL))
	}
	if organizationID != "" {
		options = append(options, option.WithOrganization(organizationID))
	}
	if tracing.Enabled() {
		options = append(options, option.WithMiddleware(newOpenAITracing(customPromptSuffix)))
	}

	return &OpenAI{
		client: openai.NewClient(options...),
	}
}

// Complete returns a chat completion and any usage reported by the provider, including on error.
func (c *OpenAI) Complete(ctx context.Context, req domain.CompletionRequest) (domain.CompletionResponse, error) {
	messages := make([]openai.ChatCompletionMessageParamUnion, 0, len(req.Messages))
	for _, message := range req.Messages {
		converted, err := toOpenAIMessage(message)
		if err != nil {
			return domain.CompletionResponse{}, err
		}
		messages = append(messages, converted)
	}

	var tools []openai.ChatCompletionToolUnionParam
	if len(req.Tools) > 0 {
		tools = make([]openai.ChatCompletionToolUnionParam, 0, len(req.Tools))
		for _, tool := range req.Tools {
			parameters, err := openAIFunctionParameters(tool.ParametersJSONSchema)
			if err != nil {
				return domain.CompletionResponse{}, err
			}
			tools = append(tools, openai.ChatCompletionToolUnionParam{
				OfFunction: &openai.ChatCompletionFunctionToolParam{
					Function: openai.FunctionDefinitionParam{
						Name:        strings.TrimSpace(tool.Name),
						Description: openai.String(strings.TrimSpace(tool.Description)),
						Parameters:  parameters,
					},
				},
			})
		}
	}

	params := openai.ChatCompletionNewParams{
		Model:           strings.TrimSpace(req.Model),
		Messages:        messages,
		Temperature:     openai.Float(req.Temperature),
		MaxTokens:       openai.Int(int64(req.MaxTokens)),
		Tools:           tools,
		ReasoningEffort: shared.ReasoningEffort(req.ReasoningEffort),
	}
	if req.StructuredOutput != nil {
		params.ResponseFormat = openai.ChatCompletionNewParamsResponseFormatUnion{
			OfJSONSchema: &openai.ResponseFormatJSONSchemaParam{
				JSONSchema: openai.ResponseFormatJSONSchemaJSONSchemaParam{
					Name:        req.StructuredOutput.Name,
					Description: openai.String(req.StructuredOutput.Description),
					Schema:      req.StructuredOutput.Schema,
					Strict:      openai.Bool(true),
				},
			},
		}
	}

	var httpResponse *http.Response
	response, err := c.client.Chat.Completions.New(ctx, params, option.WithResponseInto(&httpResponse))
	var result domain.CompletionResponse
	if response != nil {
		result.Usage = providerTokenUsage(
			response.Usage.PromptTokens, response.Usage.CompletionTokens, response.Usage.TotalTokens,
		)
	} else if err != nil {
		result.Usage = httpErrorTokenUsage(httpResponse)
	}
	if err != nil {
		return result, safeChatCompletionError(err, req.StructuredOutput != nil)
	}
	if response == nil || len(response.Choices) == 0 {
		return result, fmt.Errorf("chat completion response does not contain choices")
	}

	message := response.Choices[0].Message
	toolCalls := make([]domain.ModelToolCall, 0, len(message.ToolCalls))
	for _, toolCall := range message.ToolCalls {
		functionCall, ok := toolCall.AsAny().(openai.ChatCompletionMessageFunctionToolCall)
		if !ok {
			continue
		}
		toolCalls = append(toolCalls, domain.ModelToolCall{
			ID:        functionCall.ID,
			Name:      functionCall.Function.Name,
			Arguments: functionCall.Function.Arguments,
		})
	}

	result.Content = strings.TrimSpace(message.Content)
	result.ToolCalls = toolCalls
	result.Refusal = strings.TrimSpace(message.Refusal)
	result.FinishReason = strings.TrimSpace(response.Choices[0].FinishReason)
	return result, nil
}

func openAIFunctionParameters(schema any) (shared.FunctionParameters, error) {
	switch value := schema.(type) {
	case shared.FunctionParameters:
		return value, nil
	case map[string]any:
		return shared.FunctionParameters(value), nil
	default:
		return nil, fmt.Errorf("tool parameters JSON schema must be an object")
	}
}

// Provider and transport errors can include arbitrary response content and URLs.
func safeChatCompletionError(err error, hasJSONSchemaOutput bool) error {
	if hasJSONSchemaOutput && isUnsupportedJSONSchemaOutput(err) {
		return errors.New("chat completion provider does not support strict JSON schema response format")
	}
	return safeProviderError("chat completion", err)
}

func isUnsupportedJSONSchemaOutput(err error) bool {
	var apiError *openai.Error
	if !errors.As(err, &apiError) ||
		(apiError.Code != "unsupported_parameter" && apiError.Code != "unsupported_value") {
		return false
	}

	return mentionsResponseFormat(apiError.Param) || mentionsResponseFormat(apiError.Message)
}

func mentionsResponseFormat(value string) bool {
	value = strings.ToLower(value)
	return strings.Contains(value, "response_format") || strings.Contains(value, "response format") ||
		strings.Contains(value, "json_schema") || strings.Contains(value, "json schema")
}

func safeProviderError(operation string, err error) error {
	var apiError *openai.Error
	switch {
	case errors.As(err, &apiError):
		switch apiError.Code {
		case "model_not_found", "unsupported_parameter", "unsupported_value", "context_length_exceeded",
			"invalid_api_key", "insufficient_quota", "rate_limit_exceeded":
			return fmt.Errorf("%s request failed with HTTP status %d (%s)", operation, apiError.StatusCode, apiError.Code)
		}
		return fmt.Errorf("%s request failed with HTTP status %d", operation, apiError.StatusCode)
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%s request failed: %w", operation, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s request failed: %w", operation, context.DeadlineExceeded)
	default:
		return fmt.Errorf("%s request failed", operation)
	}
}

// Embed returns vectors in input order and any usage reported by the provider, including on error.
func (c *OpenAI) Embed(
	ctx context.Context, model string, inputs []string,
) ([][]float64, domain.TokenUsage, error) {
	var httpResponse *http.Response
	response, err := c.client.Embeddings.New(ctx, openai.EmbeddingNewParams{
		Model: strings.TrimSpace(model),
		Input: openai.EmbeddingNewParamsInputUnion{
			OfArrayOfStrings: inputs,
		},
	}, option.WithResponseInto(&httpResponse))
	var usage domain.TokenUsage
	if response != nil {
		usage = providerTokenUsage(response.Usage.PromptTokens, 0, response.Usage.TotalTokens)
	} else if err != nil {
		usage = httpErrorTokenUsage(httpResponse)
	}
	if err != nil {
		return nil, usage, safeProviderError("embeddings", err)
	}

	if response == nil {
		return nil, usage, fmt.Errorf("unexpected embeddings size: got 0, expected %d", len(inputs))
	}
	if len(response.Data) != len(inputs) {
		return nil, usage, fmt.Errorf("unexpected embeddings size: got %d, expected %d", len(response.Data), len(inputs))
	}

	slices.SortFunc(response.Data, func(left, right openai.Embedding) int {
		return int(left.Index - right.Index)
	})

	vectors := make([][]float64, 0, len(response.Data))
	for idx, item := range response.Data {
		if int(item.Index) != idx {
			return nil, usage, fmt.Errorf("unexpected embeddings index %d at position %d", item.Index, idx)
		}
		if len(item.Embedding) == 0 {
			return nil, usage, fmt.Errorf("empty embedding at index %d", idx)
		}
		vectors = append(vectors, item.Embedding)
	}

	return vectors, usage, nil
}

func httpErrorTokenUsage(response *http.Response) domain.TokenUsage {
	if response == nil || response.StatusCode < http.StatusBadRequest || response.Body == nil {
		return domain.TokenUsage{}
	}

	// The SDK replaces the HTTP error body with an in-memory copy before returning.
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return domain.TokenUsage{}
	}
	response.Body = io.NopCloser(bytes.NewReader(body))

	var payload struct {
		Usage openai.CompletionUsage `json:"usage"`
	}
	if err = json.Unmarshal(body, &payload); err != nil {
		return domain.TokenUsage{}
	}
	usage := payload.Usage
	return providerTokenUsage(usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens)
}

func providerTokenUsage(input, output, total int64) domain.TokenUsage {
	if total == 0 {
		total = input + output
	}
	return domain.TokenUsage{InputTokens: input, OutputTokens: output, TotalTokens: total}
}

func toOpenAIMessage(message domain.ModelMessage) (openai.ChatCompletionMessageParamUnion, error) {
	switch strings.ToLower(strings.TrimSpace(message.Role)) {
	case "system":
		return openai.SystemMessage(message.Content), nil
	case "user":
		return openai.UserMessage(message.Content), nil
	case roleAssistant:
		assistantMessage := openai.ChatCompletionAssistantMessageParam{}
		if strings.TrimSpace(message.Content) != "" {
			assistantMessage.Content.OfString = openai.String(message.Content)
		}
		if strings.TrimSpace(message.Name) != "" {
			assistantMessage.Name = openai.String(strings.TrimSpace(message.Name))
		}
		for _, toolCall := range message.ToolCalls {
			assistantMessage.ToolCalls = append(
				assistantMessage.ToolCalls,
				openai.ChatCompletionMessageToolCallUnionParam{
					OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
						ID: strings.TrimSpace(toolCall.ID),
						Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
							Name:      strings.TrimSpace(toolCall.Name),
							Arguments: toolCall.Arguments,
						},
					},
				},
			)
		}
		return openai.ChatCompletionMessageParamUnion{
			OfAssistant: &assistantMessage,
		}, nil
	case "tool":
		toolCallID := strings.TrimSpace(message.ToolCallID)
		if toolCallID == "" {
			return openai.ChatCompletionMessageParamUnion{}, fmt.Errorf("tool message requires tool_call_id")
		}
		return openai.ToolMessage(message.Content, toolCallID), nil
	case "function":
		name := strings.TrimSpace(message.Name)
		if name == "" {
			return openai.ChatCompletionMessageParamUnion{}, fmt.Errorf("function message requires name")
		}
		return openai.ChatCompletionMessageParamOfFunction(message.Content, name), nil
	default:
		return openai.ChatCompletionMessageParamUnion{}, fmt.Errorf("unsupported message role %q", message.Role)
	}
}
