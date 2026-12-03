package provider

import (
	"encoding/json"
	"net/http"
	"strings"

	langwatch "github.com/langwatch/langwatch/sdks/go"
	otelopenai "github.com/langwatch/langwatch/sdks/go/instrumentation/openai"
	"github.com/langwatch/langwatch/sdks/go/instrumentation/openaiformat"
	"github.com/langwatch/langwatch/sdks/go/instrumentation/otelhttp"
	"github.com/openai/openai-go/v3/option"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
)

func newOpenAITracing(customPromptSuffix string) option.Middleware {
	extractor := chatTraceExtractor{customPromptSuffix: customPromptSuffix}
	chatTracer := otelhttp.New(otelhttp.Config{
		TracerName: "github.com/langwatch/langwatch/sdks/go/instrumentation/openai",
		Provider:   semconv.GenAIProviderNameOpenAI,
		Extractors: []otelhttp.Extractor{extractor},
		OperationAttrs: func(req *http.Request) []attribute.KeyValue {
			return openaiformat.OperationAttrs(req.URL.Path)
		},
	})
	otherEndpoints := otelopenai.Middleware("swarm-deploy")
	return func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/chat/completions") {
			var transportErr error
			response, err := chatTracer.Handle(req, func(req *http.Request) (*http.Response, error) {
				response, err := next(req)
				if err != nil {
					transportErr = err
					return response, safeChatCompletionError(err, false)
				}
				return response, nil
			})
			if transportErr != nil {
				return response, transportErr
			}
			return response, err
		}
		return otherEndpoints(req, next)
	}
}

// The extractor receives a telemetry copy of the HTTP body. The provider and
// the application still receive the original request and response respectively.
type chatTraceExtractor struct {
	openaiformat.ChatExtractor
	customPromptSuffix string
}

func (e chatTraceExtractor) ExtractRequest(
	span *langwatch.Span, raw []byte, capture langwatch.DataCaptureMode,
) bool {
	if capture.CaptureInput() {
		raw, capture = redactChatTrace(raw, capture, e.redactRequest)
	}
	return e.ChatExtractor.ExtractRequest(span, raw, capture)
}

func (e chatTraceExtractor) ExtractNonStreaming(
	span *langwatch.Span, raw []byte, capture langwatch.DataCaptureMode,
) {
	if capture.CaptureOutput() {
		raw, capture = redactChatTrace(raw, capture, redactCompletionTrace)
	}
	e.ChatExtractor.ExtractNonStreaming(span, raw, capture)
}

func (chatTraceExtractor) NewStreamAccumulator() otelhttp.StreamAccumulator {
	// The assistant uses non-streaming completions. Ignore unexpected streams.
	return otelhttp.NoopAccumulator{}
}

func redactChatTrace(
	raw []byte, capture langwatch.DataCaptureMode, redact func(otelhttp.JSONObject) bool,
) ([]byte, langwatch.DataCaptureMode) {
	body, ok := otelhttp.ParseBody(raw)
	if !ok {
		return raw, langwatch.DataCaptureNone
	}
	if !redact(body) {
		return raw, capture
	}
	redacted, err := json.Marshal(body)
	if err != nil {
		return raw, langwatch.DataCaptureNone
	}
	return redacted, capture
}

func (e chatTraceExtractor) redactRequest(body otelhttp.JSONObject) bool {
	messages, _ := body["messages"].([]any)
	omittedResults := make(map[string]string)
	changed := false
	for _, item := range messages {
		message, _ := item.(otelhttp.JSONObject)
		switch message["role"] {
		case roleAssistant:
			changed = redactToolCalls(message, omittedResults) || changed
		case "tool":
			id, _ := message["tool_call_id"].(string)
			if replacement, ok := omittedResults[id]; ok {
				message["content"] = replacement
				changed = true
			}
		case "system":
			changed = e.redactCustomPrompt(message) || changed
		}
	}
	return changed
}

func (e chatTraceExtractor) redactCustomPrompt(message otelhttp.JSONObject) bool {
	if e.customPromptSuffix == "" {
		return false
	}
	content, _ := message["content"].(string)
	if prefix, ok := strings.CutSuffix(content, e.customPromptSuffix); ok {
		message["content"] = prefix
		return true
	}
	return false
}

func redactCompletionTrace(body otelhttp.JSONObject) bool {
	choices, _ := body["choices"].([]any)
	changed := false
	for _, item := range choices {
		choice, _ := item.(otelhttp.JSONObject)
		message, _ := choice["message"].(otelhttp.JSONObject)
		changed = redactToolCalls(message, nil) || changed
	}
	return changed
}

func redactToolCalls(message otelhttp.JSONObject, omittedResults map[string]string) bool {
	calls, _ := message["tool_calls"].([]any)
	changed := false
	for _, item := range calls {
		call, _ := item.(otelhttp.JSONObject)
		function, _ := call["function"].(otelhttp.JSONObject)
		name, _ := function["name"].(string)
		var replacement string
		switch strings.TrimSpace(name) {
		case string(config.AssistantToolNameSwarmDeployConfigGet):
			function["arguments"] = "{}"
			changed = true
			replacement = "[configuration result omitted]"
		case string(config.AssistantToolNameReleaseList), string(config.AssistantToolNameReleaseGet):
			replacement = "[release result omitted]"
		case string(config.AssistantToolNameArtifactSearch), string(config.AssistantToolNamePostmortemSearch),
			string(config.AssistantToolNamePostmortemGet), string(config.AssistantToolNamePostmortemGenerate):
			replacement = "[incident memory result omitted]"
		default:
			continue
		}
		if id, ok := call["id"].(string); ok && omittedResults != nil {
			omittedResults[id] = replacement
		}
	}
	return changed
}
