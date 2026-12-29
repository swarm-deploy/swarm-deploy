package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/traceexplorer"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	v1 "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	traceFailureID  = "11111111222222223333333344444444"
	traceSuccessID  = "55555555666666667777777788888888"
	traceDatabaseID = "3333333333333333"
	traceMarker     = "trace-result-only-87de"
	traceQuery      = `{"trace_id":"` + traceFailureID + `"}`
)

func traceTestClient(t *testing.T, endpoint string) *traceexplorer.Client {
	t.Helper()
	c, err := traceexplorer.NewClient(endpoint)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, c.Close()) })
	return c
}

func localTraceServer(t *testing.T, interceptor grpc.UnaryServerInterceptor) *traceexplorer.Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := grpc.NewServer(grpc.UnaryInterceptor(interceptor))
	v1.RegisterTraceReadServiceServer(server, v1.UnimplementedTraceReadServiceServer{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return traceTestClient(t, listener.Addr().String())
}

func TestTraceToolsThroughChat(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()), sdktrace.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous); require.NoError(t, provider.Shutdown(context.Background())) })
	client := localTraceServer(t, func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
		_, ok := ctx.Deadline()
		assert.True(t, ok)
		switch q := req.(type) {
		case *v1.ListServicesRequest:
			return &v1.ListServicesResponse{Services: []string{"checkout"}}, nil
		case *v1.ListOperationsRequest:
			assert.Equal(t, "checkout", q.ServiceName)
			return &v1.ListOperationsResponse{Operations: []string{"POST /orders"}}, nil
		case *v1.SearchTracesRequest:
			assert.Equal(t, "checkout", q.ServiceName)
			return &v1.SearchTracesResponse{Traces: []*v1.TraceSummary{{TraceId: traceSuccessID}, {TraceId: traceFailureID}}}, nil
		case *v1.GetCompressedTraceRequest:
			assert.Equal(t, traceFailureID, q.TraceId)
			assert.Equal(t, v1.Profile_COMPACT, q.Profile)
			return &v1.GetCompressedTraceResponse{Json: []byte(`{"trace_id":"` + traceFailureID + `","completeness":"PARTIAL","truncated":true,"error":"HTTP 500 NOT NULL ` + traceMarker + `","span_id":"` + traceDatabaseID + `"}`), Truncated: true, Completeness: v1.Completeness_PARTIAL}, nil
		case *v1.GetSpanDetailsRequest:
			assert.Equal(t, traceFailureID, q.TraceId)
			assert.Equal(t, []string{traceDatabaseID}, q.SpanIds)
			return &v1.GetSpanDetailsResponse{Json: []byte(`{"trace_id":"` + traceFailureID + `","spans":[{"span_id":"` + traceDatabaseID + `","error":"NOT NULL ` + traceMarker + `"}]}`), Completeness: v1.Completeness_PARTIAL}, nil
		default:
			t.Errorf("unexpected RPC %T", req)
			return nil, status.Error(codes.Unimplemented, "unexpected")
		}
	})
	runTraceChat(t, client, false)
	require.NotEmpty(t, recorder.Ended())
	found := false
	for _, span := range recorder.Ended() {
		assert.NotContains(t, fmt.Sprint(span.Attributes(), span.Events()), traceMarker)
		assert.NotContains(t, fmt.Sprint(span.Attributes(), span.Events(), span.Status()), "TRACE_SECRET_812")
		if span.Name() == "tool trace_get" {
			found = true
		}
	}
	assert.True(t, found)
}

// Run after the Trace Explorer Jaeger smoke test seeds the two checkouts.
func TestTraceExplorerLive(t *testing.T) {
	endpoint := os.Getenv("TRACE_LIVE_GRPC")
	if endpoint == "" {
		t.Skip("set TRACE_LIVE_GRPC for a seeded Trace Explorer instance")
	}
	runTraceChat(t, traceTestClient(t, endpoint), true)
}

func runTraceChat(t *testing.T, client *traceexplorer.Client, live bool) {
	t.Helper()
	ctrl := gomock.NewController(t)
	logs := swarm.NewMockServiceManager(ctrl)
	logs.EXPECT().Logs(gomock.Any(), swarm.NewServiceReference("stack", "api"), gomock.Any()).Return(swarm.ServiceLogsResult{
		Lines: []string{`2026-04-18T12:00:00Z {"message":"HTTP 500","trace_id":"` + traceFailureID + `","span_id":"1111111111111111"}`},
	}, nil)
	allowed := []string{"trace_search", "trace_get", "trace_operation_list", "trace_service_list", "service_logs_get"}
	executor := tools.NewExecutor(tools.Dependencies{Traces: client, SwarmServices: logs, Metrics: metrics.NopMCP{},
		Spec: config.Spec{Assistant: config.AssistantSpec{Tools: allowed}}})
	model := domain.NewMockCompleter(ctrl)
	call := func(id, name, args string) (domain.CompletionResponse, error) {
		return domain.CompletionResponse{ToolCalls: []domain.ModelToolCall{{ID: id, Name: name, Arguments: args}}}, nil
	}
	step := 0
	model.EXPECT().Complete(gomock.Any(), gomock.Any()).Times(10).DoAndReturn(
		func(_ context.Context, req domain.CompletionRequest) (domain.CompletionResponse, error) {
			step++
			attached := slices.ContainsFunc(req.Tools, func(tool domain.ModelTool) bool { return tool.Name == "trace_get" })
			switch step {
			case 1:
				assert.False(t, attached)
				return call("load", engine.ToolLoadToolName, `{"names":["traces"]}`)
			case 2:
				assert.True(t, attached)
				calls := []domain.ModelToolCall{
					{ID: "services", Name: "trace_service_list", Arguments: `{"limit":10}`},
					{ID: "ops", Name: "trace_operation_list", Arguments: `{"service_name":"checkout"}`},
				}
				if !live {
					calls = append(calls, domain.ModelToolCall{ID: "invalid", Name: "trace_search", Arguments: `{"service_name":"checkout","from":"TRACE_SECRET_812","to":"2026-01-01T00:10:00Z"}`})
				}
				return domain.CompletionResponse{ToolCalls: calls}, nil
			case 3:
				if !live {
					assert.Contains(t, toolResultContent(t, req, "invalid"), "invalid trace tool arguments")
				}
				assert.Contains(t, toolResultContent(t, req, "services"), "checkout")
				assert.Contains(t, toolResultContent(t, req, "ops"), "POST /orders")
				assert.Contains(t, toolResultContent(t, req, "ops"), "checkout")
				now := time.Now().UTC()
				return call("search", "trace_search", fmt.Sprintf(`{"service_name":"checkout","from":"%s","to":"%s"}`, now.Add(-time.Hour).Format(time.RFC3339), now.Add(time.Minute).Format(time.RFC3339)))
			case 4:
				result := toolResultContent(t, req, "search")
				assert.Contains(t, result, traceFailureID)
				assert.Contains(t, result, traceSuccessID)
				assert.Contains(t, result, "filters")
				return call("logs", "service_logs_get", `{"stack_name":"stack","service_name":"api"}`)
			case 5:
				var entry struct {
					Summary struct {
						Groups []struct {
							ID string `json:"trace_id"`
						} `json:"groups"`
					} `json:"summary"`
				}
				if !assert.NoError(t, json.Unmarshal([]byte(toolResultContent(t, req, "logs")), &entry)) ||
					!assert.Len(t, entry.Summary.Groups, 1) {
					return domain.CompletionResponse{}, errors.New("missing log example")
				}
				assert.Equal(t, traceFailureID, entry.Summary.Groups[0].ID)
				return call("compact", "trace_get", fmt.Sprintf(`{"trace_id":"%s"}`, entry.Summary.Groups[0].ID))
			case 6:
				result := toolResultContent(t, req, "compact")
				assert.True(t, strings.HasPrefix(result, "{"), result)
				assert.Contains(t, result, traceFailureID)
				assert.NotContains(t, result, traceSuccessID)
				assert.Contains(t, result, "500")
				assert.Contains(t, result, traceDatabaseID)
				if !live {
					assert.Contains(t, result, traceMarker)
					assert.Contains(t, result, `"truncated":true`)
					assert.Contains(t, result, "PARTIAL")
				}
				return call("details", "trace_get", `{"trace_id":"`+traceFailureID+`","span_ids":["`+traceDatabaseID+`"]}`)
			case 8:
				assert.Contains(t, req.Messages[0].Content, traceFailureID)
				assert.Contains(t, req.Messages[0].Content, traceDatabaseID)
				assert.NotContains(t, req.Messages[0].Content, traceMarker)
				return call("reload", engine.ToolLoadToolName, `{"names":["traces"]}`)
			case 9:
				assert.True(t, attached)
				return call("again", "trace_get", `{"trace_id":"`+traceFailureID+`","span_ids":["`+traceDatabaseID+`"]}`)
			case 10:
				result := toolResultContent(t, req, "again")
				assert.Contains(t, result, traceDatabaseID)
				if live {
					assert.Contains(t, result, "INSERT INTO orders VALUES")
				}
				return domain.CompletionResponse{Content: "Same trace."}, nil
			default:
				assert.True(t, slices.ContainsFunc(req.Messages, func(m domain.ModelMessage) bool {
					return slices.ContainsFunc(m.ToolCalls, func(c domain.ModelToolCall) bool {
						return c.ID == "details" && strings.Contains(c.Arguments, traceDatabaseID)
					})
				}))
				result := toolResultContent(t, req, "details")
				assert.Contains(t, result, "NOT NULL")
				assert.Contains(t, result, traceDatabaseID)
				assert.NotContains(t, result, `"1111111111111111"`)
				if live {
					assert.Contains(t, result, "INSERT INTO orders VALUES")
				}
				return domain.CompletionResponse{Content: "Investigation complete."}, nil
			}
		})
	history := newSQLHistory(t)
	service := newTestChatService(Config{Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, Enabled: true,
		ModelName: "test-model", MaxTokens: 200, ConversationInMemoryTTL: time.Hour, ConversationHistory: history, AllowedTools: allowed},
		newTestConversationStorage(), serviceStore(t, nil), model, executor, &dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	reply := service.Chat(t.Context(), domain.ChatRequest{Message: "Why did checkout return HTTP 500?", ReadOnly: true, WaitTimeoutMS: 30000})
	require.Equal(t, domain.StatusCompleted, reply.Status, reply.ErrorMessage)
	stored, found, err := history.ReadChat(t.Context(), reply.ConversationID)
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, slices.ContainsFunc(stored.Turns, func(turn domain.Turn) bool {
		return slices.ContainsFunc(turn.ToolCalls, func(c domain.ToolCall) bool {
			return c.Name == "trace_get" && strings.Contains(c.Arguments, traceDatabaseID) && strings.Contains(c.Result, "NOT NULL")
		})
	}))
	follow := service.Chat(t.Context(), domain.ChatRequest{ConversationID: reply.ConversationID, Message: "What SQL did that span execute?", ReadOnly: true, WaitTimeoutMS: 30000})
	require.Equal(t, domain.StatusCompleted, follow.Status, follow.ErrorMessage)
}

func TestTraceToolBoundaries(t *testing.T) {
	client := localTraceServer(t, func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
		switch q := req.(type) {
		case *v1.SearchTracesRequest:
			if q.ErrorsOnly {
				return nil, status.Error(codes.Unimplemented, "Jaeger duration_min applies to spans, not traces")
			}
			return &v1.SearchTracesResponse{Completeness: v1.Completeness_UNKNOWN}, nil
		default:
			t.Errorf("unexpected RPC %T", req)
			return nil, errors.New("unexpected")
		}
	})
	for _, deps := range []tools.Dependencies{
		{Metrics: metrics.NopMCP{}},
		{Traces: client, Metrics: metrics.NopMCP{}, Spec: config.Spec{Assistant: config.AssistantSpec{Tools: []string{"trace_search"}}}},
	} {
		executor := tools.NewExecutor(deps)
		_, err := executor.Execute(t.Context(), routing.Request{ToolName: "trace_get", Payload: traceQuery})
		require.Error(t, err)
		assert.False(t, slices.ContainsFunc(executor.Definitions(), func(d routing.ToolDefinition) bool { return d.Name == "trace_get" }))
	}
	executor := tools.NewExecutor(tools.Dependencies{Traces: client, Metrics: metrics.NopMCP{}})
	for _, args := range []string{`"profile":"full"`, `"span_ids":[]`, `"span_ids":["1"]`, `"span_ids":["1234567812345678"],"max_bytes":100`, `"url":"http://x"`} {
		_, err := executor.Execute(t.Context(), routing.Request{ToolName: "trace_get", Payload: strings.TrimSuffix(traceQuery, "}") + "," + args + "}"})
		require.Error(t, err)
	}
	search := routing.Request{ToolName: "trace_search", Payload: `{"service_name":"checkout","from":"2026-01-01T00:00:00Z","to":"2026-01-01T00:10:00Z"}`}
	result, err := executor.Execute(t.Context(), search)
	require.NoError(t, err)
	assert.Contains(t, result, `"traces":[]`)
	assert.Contains(t, result, "UNKNOWN")
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		var ctx context.Context
		var cancel context.CancelFunc
		if cause == context.Canceled {
			ctx, cancel = context.WithCancel(t.Context())
		} else {
			ctx, cancel = context.WithDeadline(t.Context(), time.Unix(1, 0))
		}
		cancel()
		_, err = executor.Execute(ctx, search)
		assert.ErrorIs(t, err, cause)
	}
	search.Payload = `{"service_name":"checkout","from":"2026-01-01T00:00:00Z","to":"2026-01-01T00:10:00Z","errors_only":true}`
	_, err = executor.Execute(t.Context(), search)
	require.ErrorContains(t, err, "Jaeger duration_min applies to spans, not traces")
}

func TestTraceLoadCannotExpandAllowlist(t *testing.T) {
	client := localTraceServer(t, func(_ context.Context, req any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
		t.Errorf("forbidden request reached Trace Explorer: %T", req)
		return nil, status.Error(codes.PermissionDenied, "unexpected")
	})
	allowed := []string{"trace_search"}
	executor := tools.NewExecutor(tools.Dependencies{Traces: client, Metrics: metrics.NopMCP{},
		Spec: config.Spec{Assistant: config.AssistantSpec{Tools: allowed}}})
	model := domain.NewMockCompleter(gomock.NewController(t))
	replies := []domain.CompletionResponse{
		{ToolCalls: []domain.ModelToolCall{{ID: "deny", Name: engine.ToolLoadToolName, Arguments: `{"names":["trace_get"]}`}}},
		{ToolCalls: []domain.ModelToolCall{{ID: "load", Name: engine.ToolLoadToolName, Arguments: `{"names":["traces"]}`}}},
		{ToolCalls: []domain.ModelToolCall{{ID: "direct", Name: "trace_get", Arguments: traceQuery}}},
		{Content: "No evidence."},
		{Content: "No new evidence."},
	}
	step := 0
	model.EXPECT().Complete(gomock.Any(), gomock.Any()).Times(len(replies)).DoAndReturn(
		func(_ context.Context, req domain.CompletionRequest) (domain.CompletionResponse, error) {
			for _, tool := range req.Tools {
				assert.NotEqual(t, "trace_get", tool.Name)
			}
			if step == 0 {
				assert.NotContains(t, req.Messages[0].Content, "trace_get")
			}
			if step == 2 || step == 4 {
				assert.True(t, slices.ContainsFunc(req.Tools, func(tool domain.ModelTool) bool { return tool.Name == "trace_search" }))
			}
			reply := replies[step]
			step++
			return reply, nil
		})
	service := newTestChatService(Config{Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, Enabled: true,
		ModelName: "test-model", MaxTokens: 200, ConversationInMemoryTTL: time.Hour, ConversationHistory: newSQLHistory(t), AllowedTools: allowed},
		newTestConversationStorage(), serviceStore(t, nil), model, executor, &dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	first := service.Chat(t.Context(), domain.ChatRequest{Message: "Can I inspect a trace?"})
	require.Equal(t, domain.StatusCompleted, first.Status, first.ErrorMessage)
	second := service.Chat(t.Context(), domain.ChatRequest{ConversationID: first.ConversationID, Message: "Check again."})
	require.Equal(t, domain.StatusCompleted, second.Status, second.ErrorMessage)
}

func TestTraceCancellationReachesSource(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	client := localTraceServer(t, func(ctx context.Context, _ any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := client.Read(ctx, domain.TraceRead{TraceID: traceFailureID})
		done <- err
	}()
	select {
	case <-started:
		cancel()
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.ErrorIs(t, <-done, context.Canceled)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not observe cancellation")
	}
}

func TestTraceToolsAcceptOptionalNulls(t *testing.T) {
	client := localTraceServer(t, func(_ context.Context, req any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
		switch q := req.(type) {
		case *v1.ListOperationsRequest:
			assert.Equal(t, uint32(101), q.Offset)
			assert.Equal(t, uint32(10), q.Limit)
			return &v1.ListOperationsResponse{}, nil
		case *v1.SearchTracesRequest:
			assert.False(t, q.ErrorsOnly)
			assert.Equal(t, "int", q.SpanAttributeTypes["code"])
			assert.Equal(t, "500", q.SpanAttributes["code"])
			return &v1.SearchTracesResponse{}, nil
		case *v1.GetCompressedTraceRequest:
			assert.Equal(t, v1.Profile_COMPACT, q.Profile)
			return &v1.GetCompressedTraceResponse{Json: []byte(`{"trace_id":"` + traceFailureID + `","completeness":"UNKNOWN","truncated":false}`)}, nil
		default:
			t.Fatalf("unexpected %T", req)
			return nil, nil
		}
	})
	executor := tools.NewExecutor(tools.Dependencies{Traces: client, Metrics: metrics.NopMCP{}})
	for _, req := range []routing.Request{
		{ToolName: "trace_operation_list", Payload: `{"service_name":"checkout","limit":null,"offset":101}`},
		{ToolName: "trace_get", Payload: `{"trace_id":"` + traceFailureID + `","span_ids":null,"max_bytes":null,"profile":null}`},
		{ToolName: "trace_search", Payload: `{"service_name":"checkout","from":"2026-01-01T00:00:00Z","to":"2026-01-03T00:10:00Z","errors_only":null,"span_attributes":{"code":500}}`},
	} {
		_, err := executor.Execute(t.Context(), req)
		require.NoError(t, err)
	}
	for _, req := range []routing.Request{
		{ToolName: "trace_service_list", Payload: `null`},
		{ToolName: "trace_search", Payload: `{"service_name":"checkout","from":"2026-01-01T00:00:00Z","to":"2026-01-01T00:10:00Z","span_attributes":{"key":null}}`},
	} {
		_, err := executor.Execute(t.Context(), req)
		require.Error(t, err)
	}
}
