package llmprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestOpenAITracingOmitsReleaseResultsOnlyFromTelemetry(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()), sdktrace.WithSpanProcessor(recorder))
	previousProvider := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previousProvider)
		require.NoError(t, provider.Shutdown(context.Background()))
	})

	for _, tool := range []string{"release_list", "release_get"} {
		t.Run(tool, func(t *testing.T) {
			const releaseBody = "release-body-telemetry-canary"
			const configResult = "configuration-telemetry-canary"
			const ordinaryResult = "visible-deployment-result"
			captured := make(chan []llm.Message, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Messages []struct {
						Role       string `json:"role"`
						Content    string `json:"content"`
						ToolCallID string `json:"tool_call_id"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); !assert.NoError(t, err) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				messages := make([]llm.Message, 0, len(request.Messages))
				for _, message := range request.Messages {
					messages = append(messages, llm.Message{Role: message.Role, Content: message.Content, ToolCallID: message.ToolCallID})
				}
				captured <- messages
				w.Header().Set("Content-Type", "application/json")
				_, err := fmt.Fprint(w, `{"id":"response","model":"test","choices":[{"index":0,"message":{"role":"assistant","content":"summary"},"finish_reason":"stop"}]}`)
				assert.NoError(t, err)
			}))
			defer server.Close()
			client := &OpenAI{client: openai.NewClient(
				option.WithBaseURL(server.URL), option.WithAPIKey("test"), option.WithMiddleware(newOpenAITracing("")),
			)}
			messages := []llm.Message{
				{Role: "assistant", ToolCalls: []llm.ToolCall{
					{ID: "release", Name: tool, Arguments: `{"id":"release-id"}`},
					{ID: "config", Name: "swarm_deploy_config_get", Arguments: `{}`},
					{ID: "deployment", Name: "deployment_get", Arguments: `{"id":"deployment-id"}`},
				}},
				{Role: "tool", ToolCallID: "deployment", Content: ordinaryResult},
				{Role: "tool", ToolCallID: "release", Content: releaseBody},
				{Role: "tool", ToolCallID: "config", Content: configResult},
			}
			spanOffset := len(recorder.Ended())
			response, err := client.Complete(t.Context(), llm.CompletionRequest{Model: "test", Messages: messages})
			require.NoError(t, err)
			assert.Equal(t, "summary", response.Content)
			assert.Equal(t, messages[1:], (<-captured)[1:], "the provider must receive the original tool results")
			assert.Equal(t, releaseBody, messages[2].Content)

			spans := recorder.Ended()[spanOffset:]
			require.NotEmpty(t, spans)
			var attributes string
			for _, span := range spans {
				attributes += fmt.Sprint(span.Attributes())
			}
			assert.Contains(t, attributes, "[release result omitted]")
			assert.Contains(t, attributes, "[configuration result omitted]")
			assert.Contains(t, attributes, ordinaryResult)
			assert.NotContains(t, attributes, releaseBody)
			assert.NotContains(t, attributes, configResult)
		})
	}
}
