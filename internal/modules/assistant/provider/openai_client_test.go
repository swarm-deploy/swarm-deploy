package provider

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	openai "github.com/openai/openai-go/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompleteSendsStrictJSONSchemaOutput(t *testing.T) {
	requests := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		require.NoError(t, json.UnmarshalRead(r.Body, &request))
		requests <- request
		w.Header().Set("Content-Type", "application/json")
		_, err := fmt.Fprint(w, `{"choices":[{"message":{"content":"{}"},"finish_reason":"stop"}]}`)
		assert.NoError(t, err)
	}))
	defer server.Close()

	schema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"value": map[string]any{"type": "string"}},
		"required":             []string{"value"},
		"additionalProperties": false,
	}
	client := NewOpenAIClient(server.URL, "synthetic-api-key", "", "")
	_, err := client.Complete(t.Context(), Request{
		Model:    "test-model",
		Messages: []Message{{Role: "user", Content: "test"}},
		JSONSchemaOutput: &JSONSchemaOutput{
			Name: "assistant_postmortem", Description: "Incident postmortem", Schema: schema,
		},
	})
	require.NoError(t, err)

	request := <-requests
	responseFormat := requireMap(t, request["response_format"])
	assert.Equal(t, "json_schema", responseFormat["type"])
	jsonSchema := requireMap(t, responseFormat["json_schema"])
	assert.Equal(t, "assistant_postmortem", jsonSchema["name"])
	assert.Equal(t, "Incident postmortem", jsonSchema["description"])
	assert.Equal(t, true, jsonSchema["strict"])
}

func requireMap(t *testing.T, value any) map[string]any {
	t.Helper()
	result, ok := value.(map[string]any)
	require.True(t, ok)
	return result
}

func TestEmbedOmitsProviderErrorContentAndPreservesUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/embeddings", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, err := fmt.Fprint(w, `{"error":{"message":"private-query-and-service-metadata","type":"invalid_request_error","code":"private-provider-code"},"usage":{"prompt_tokens":7,"total_tokens":7}}`)
		assert.NoError(t, err)
	}))
	defer server.Close()

	client := NewOpenAIClient(server.URL, "synthetic-api-key", "", "")
	vectors, usage, err := client.Embed(context.Background(), "embedding-model", []string{"private-query"})
	require.EqualError(t, err, "embeddings request failed with HTTP status 400")
	require.Nil(t, vectors)
	require.EqualValues(t, 7, usage.InputTokens)
	require.EqualValues(t, 7, usage.TotalTokens)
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
