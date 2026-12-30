package llmprovider

import (
	"bytes"
	"context"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

func TestCompleteReasoningEffort(t *testing.T) {
	for _, effort := range []string{"", "none", "minimal", "low", "medium", "high", "xhigh", "max"} {
		t.Run("effort="+effort, func(t *testing.T) {
			requests := make(chan map[string]any, 1)
			server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "org-test", r.Header.Get("OpenAI-Organization"))
				assert.Equal(t, "/chat/completions", r.URL.Path)
				var request map[string]any
				assert.NoError(t, json.UnmarshalRead(r.Body, &request))
				requests <- request
				w.Header().Set("Content-Type", "application/json")
				_, err := fmt.Fprint(w, `{"choices":[{"message":{"content":"answer"},"finish_reason":"stop"}]}`)
				assert.NoError(t, err)
			}))

			client := newTestOpenAI(server)
			_, err := client.Complete(t.Context(), domain.CompletionRequest{
				Model: "test-model", ReasoningEffort: effort,
				Messages: []domain.ModelMessage{{Role: "user", Content: "test"}},
			})
			require.NoError(t, err)
			request := <-requests
			if effort == "" {
				assert.NotContains(t, request, "reasoning_effort")
			} else {
				assert.Equal(t, effort, request["reasoning_effort"])
			}
			assert.NotContains(t, request, "enable_thinking")
			assert.NotContains(t, request, "chat_template_kwargs")
		})
	}
}

func TestCompleteSendsStrictJSONSchemaOutput(t *testing.T) {
	requests := make(chan []byte, 1)
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestBody, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		requests <- requestBody
		w.Header().Set("Content-Type", "application/json")
		_, err = fmt.Fprint(w, `{"choices":[{"message":{"content":"{}"},"finish_reason":"stop"}]}`)
		assert.NoError(t, err)
	}))

	schema := jsonv1.RawMessage(`{"type":"object","properties":{"route":{"type":"string"},"capabilities":{"type":"array"},"operation":{"type":"object"},"scoped_request":{"type":"string"}},"required":["route","capabilities","operation","scoped_request"],"additionalProperties":false}`)
	client := newTestOpenAI(server)
	_, err := client.Complete(t.Context(), domain.CompletionRequest{
		Model:    "test-model",
		Messages: []domain.ModelMessage{{Role: "user", Content: "test"}},
		StructuredOutput: &domain.StructuredOutput{
			Name: "route_decision", Description: "Routing decision", Schema: schema,
		},
	})
	require.NoError(t, err)

	requestBody := <-requests
	var request map[string]any
	require.NoError(t, json.Unmarshal(requestBody, &request))
	responseFormat := requireMap(t, request["response_format"])
	assert.Equal(t, "json_schema", responseFormat["type"])
	jsonSchema := requireMap(t, responseFormat["json_schema"])
	assert.Equal(t, "route_decision", jsonSchema["name"])
	assert.Equal(t, "Routing decision", jsonSchema["description"])
	assert.Equal(t, true, jsonSchema["strict"])
	expectedSchema, err := json.Marshal(schema)
	require.NoError(t, err)
	actualSchema, err := json.Marshal(jsonSchema["schema"])
	require.NoError(t, err)
	assert.JSONEq(t, string(expectedSchema), string(actualSchema))
	propertiesJSON := requireRawJSONField(t, requestBody,
		"response_format", "json_schema", "schema", "properties")
	assert.Equal(t,
		[]string{"route", "capabilities", "operation", "scoped_request"},
		requireJSONObjectKeys(t, propertiesJSON),
	)
}

func TestCompleteOmitsResponseFormatWithoutSchema(t *testing.T) {
	requests := make(chan map[string]any, 1)
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		require.NoError(t, json.UnmarshalRead(r.Body, &request))
		requests <- request
		w.Header().Set("Content-Type", "application/json")
		_, err := fmt.Fprint(w, `{"choices":[{"message":{"content":"answer"},"finish_reason":"stop"}]}`)
		assert.NoError(t, err)
	}))

	client := newTestOpenAI(server)
	_, err := client.Complete(t.Context(), domain.CompletionRequest{
		Model: "test-model", Messages: []domain.ModelMessage{{Role: "user", Content: "test"}},
	})
	require.NoError(t, err)
	assert.NotContains(t, <-requests, "response_format")
}

func TestCompletePreservesRefusalAndFinishReason(t *testing.T) {
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := fmt.Fprint(w, `{"choices":[{"message":{"content":"","refusal":"cannot comply"},"finish_reason":"content_filter"}],"usage":{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11}}`)
		assert.NoError(t, err)
	}))

	client := newTestOpenAI(server)
	response, err := client.Complete(t.Context(), domain.CompletionRequest{Model: "test-model"})
	require.NoError(t, err)
	assert.Equal(t, "cannot comply", response.Refusal)
	assert.Equal(t, "content_filter", response.FinishReason)
	assert.Equal(t, domain.TokenUsage{InputTokens: 9, OutputTokens: 2, TotalTokens: 11}, response.Usage)
}

func TestToOpenAIMessageSupportsAllRoles(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		message  domain.ModelMessage
		expected string
	}{
		{name: "system", message: domain.ModelMessage{Role: "system", Content: "rules"}, expected: `{"role":"system","content":"rules"}`},
		{name: "user", message: domain.ModelMessage{Role: "user", Content: "question"}, expected: `{"role":"user","content":"question"}`},
		{
			name: "assistant with tool call",
			message: domain.ModelMessage{Role: "assistant", Content: "checking", Name: "operator", ToolCalls: []domain.ModelToolCall{{
				ID: "call-1", Name: "service_get", Arguments: `{"service":"api"}`,
			}}},
			expected: `{"role":"assistant","content":"checking","name":"operator","tool_calls":[{"id":"call-1","type":"function","function":{"name":"service_get","arguments":"{\"service\":\"api\"}"}}]}`,
		},
		{name: "tool", message: domain.ModelMessage{Role: "tool", Content: "result", ToolCallID: "call-1"}, expected: `{"role":"tool","content":"result","tool_call_id":"call-1"}`},
		{name: "legacy function", message: domain.ModelMessage{Role: "function", Content: "result", Name: "lookup"}, expected: `{"role":"function","content":"result","name":"lookup"}`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			converted, err := toOpenAIMessage(testCase.message)
			require.NoError(t, err)
			encoded, err := jsonv1.Marshal(converted)
			require.NoError(t, err)
			assert.JSONEq(t, testCase.expected, string(encoded))
		})
	}
}

func TestCompleteDoesNotRetryWithoutUnsupportedJSONSchema(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request map[string]any
		require.NoError(t, json.UnmarshalRead(r.Body, &request))
		assert.Contains(t, request, "response_format")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, err := fmt.Fprint(w, `{"error":{"message":"response_format json_schema is unsupported and private details","type":"invalid_request_error","param":"response_format","code":"unsupported_value"}}`)
		assert.NoError(t, err)
	}))

	client := newTestOpenAI(server)
	_, err := client.Complete(t.Context(), domain.CompletionRequest{
		Model: "test-model",
		StructuredOutput: &domain.StructuredOutput{
			Name: "route_decision", Schema: map[string]any{"type": "object"},
		},
	})
	require.EqualError(t, err, "chat completion provider does not support strict JSON schema response format")
	assert.Equal(t, int32(1), calls.Load())
}

func requireMap(t *testing.T, value any) map[string]any {
	t.Helper()
	result, ok := value.(map[string]any)
	require.True(t, ok)
	return result
}

func requireRawJSONField(t *testing.T, objectJSON []byte, path ...string) jsonv1.RawMessage {
	t.Helper()
	current := jsonv1.RawMessage(objectJSON)
	for _, name := range path {
		var fields map[string]jsonv1.RawMessage
		require.NoError(t, jsonv1.Unmarshal(current, &fields))
		field, ok := fields[name]
		require.True(t, ok, "JSON field %q is missing", name)
		current = field
	}
	return current
}

func requireJSONObjectKeys(t *testing.T, objectJSON []byte) []string {
	t.Helper()
	decoder := jsonv1.NewDecoder(bytes.NewReader(objectJSON))
	token, err := decoder.Token()
	require.NoError(t, err)
	require.Equal(t, jsonv1.Delim('{'), token)

	keys := make([]string, 0)
	for decoder.More() {
		key, err := decoder.Token()
		require.NoError(t, err)
		name, ok := key.(string)
		require.True(t, ok)
		keys = append(keys, name)
		var value jsonv1.RawMessage
		require.NoError(t, decoder.Decode(&value))
	}
	_, err = decoder.Token()
	require.NoError(t, err)
	return keys
}

func TestEmbedOmitsProviderErrorContentAndPreservesUsage(t *testing.T) {
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/embeddings", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, err := fmt.Fprint(w, `{"error":{"message":"private-query-and-service-metadata","type":"invalid_request_error","code":"private-provider-code"},"usage":{"prompt_tokens":7,"total_tokens":7}}`)
		assert.NoError(t, err)
	}))

	client := newTestOpenAI(server)
	vectors, usage, err := client.Embed(context.Background(), "embedding-model", []string{"private-query"})
	require.EqualError(t, err, "embeddings request failed with HTTP status 400")
	require.Nil(t, vectors)
	require.EqualValues(t, 7, usage.InputTokens)
	require.EqualValues(t, 7, usage.TotalTokens)
}

func TestEmbedPreservesInputOrder(t *testing.T) {
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/embeddings", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, err := fmt.Fprint(w, `{"data":[{"index":1,"embedding":[0,1]},{"index":0,"embedding":[1,0]}],"usage":{"prompt_tokens":4,"total_tokens":4}}`)
		assert.NoError(t, err)
	}))

	client := newTestOpenAI(server)
	vectors, usage, err := client.Embed(t.Context(), "embedding-model", []string{"first", "second"})
	require.NoError(t, err)
	assert.Equal(t, [][]float64{{1, 0}, {0, 1}}, vectors)
	assert.Equal(t, domain.TokenUsage{InputTokens: 4, TotalTokens: 4}, usage)
}

func TestSafeProviderErrorOmitsTransportURLAndPreservesCancellation(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
		is   error
	}{
		{
			name: "transport URL",
			err: &url.Error{Op: "Post", URL: "https://provider.invalid/secret-path?token=private-token",
				Err: fmt.Errorf("private transport diagnostics")},
			want: "embeddings request failed",
		},
		{
			name: "canceled", err: fmt.Errorf("private wrapper: %w", context.Canceled),
			want: "embeddings request failed: context canceled", is: context.Canceled,
		},
		{
			name: "deadline", err: fmt.Errorf("private wrapper: %w", context.DeadlineExceeded),
			want: "embeddings request failed: context deadline exceeded", is: context.DeadlineExceeded,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := safeProviderError("embeddings", tt.err)
			require.EqualError(t, err, tt.want)
			if tt.is != nil {
				require.ErrorIs(t, err, tt.is)
			}
		})
	}
}

func TestSafeChatCompletionError(t *testing.T) {
	tests := []struct {
		name string
		code string
		want string
	}{
		{
			name: "missing model",
			code: "model_not_found",
			want: "chat completion request failed with HTTP status 400 (model_not_found)",
		},
		{
			name: "unsupported parameter",
			code: "unsupported_parameter",
			want: "chat completion request failed with HTTP status 400 (unsupported_parameter)",
		},
		{
			name: "unknown provider code",
			code: "provider-echoed-sensitive-value",
			want: "chat completion request failed with HTTP status 400",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := &openai.Error{
				StatusCode: http.StatusBadRequest,
				Code:       tt.code,
				Message:    "provider error message may contain request data",
			}
			require.EqualError(t, safeChatCompletionError(err, false), tt.want)
		})
	}
}

func TestUnsupportedValueForAnotherParameterIsNotJSONSchemaCompatibilityError(t *testing.T) {
	err := &openai.Error{
		StatusCode: http.StatusBadRequest,
		Code:       "unsupported_value",
		Param:      "temperature",
		Message:    "private provider diagnostics",
	}
	require.EqualError(t, safeChatCompletionError(err, true),
		"chat completion request failed with HTTP status 400 (unsupported_value)")
}

func newTestOpenAI(server *httptest.Server) *OpenAI {
	provider := NewOpenAI("http://model.invalid", "synthetic-api-key", "org-test", "")
	provider.client = openai.NewClient(append(provider.client.Options, option.WithHTTPClient(server.Client()))...)
	return provider
}
