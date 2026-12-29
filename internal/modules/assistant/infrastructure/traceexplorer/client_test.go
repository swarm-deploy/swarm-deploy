package traceexplorer

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	v1 "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func testClient(t *testing.T, handler grpc.UnaryServerInterceptor) *Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := grpc.NewServer(grpc.UnaryInterceptor(handler))
	v1.RegisterTraceReadServiceServer(srv, v1.UnimplementedTraceReadServiceServer{})
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(srv.Stop)
	client, err := NewClient(listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	return client
}

func TestClientProfilesAndSourceDiagnostics(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	client := testClient(t, func(_ context.Context, request any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
		q := request.(*v1.GetCompressedTraceRequest)
		assert.Equal(t, id, q.TraceId)
		switch q.MaxBytes {
		case 1:
			return &v1.GetCompressedTraceResponse{Json: []byte(`{"trace_id":"` + id + `"}`)}, nil
		case 2:
			return &v1.GetCompressedTraceResponse{Json: []byte(`{} `)}, nil
		case 3:
			return nil, status.Error(codes.NotFound, "trace not found")
		case 4:
			return nil, status.Error(codes.ResourceExhausted, "response exceeds 16 MiB")
		case 5:
			return nil, status.Error(codes.Unavailable, "invalid response from Tempo")
		}
		return &v1.GetCompressedTraceResponse{Json: []byte(fmt.Sprintf(`{"trace_id":"%s","profile":"%s","completeness":"unknown","truncated":false}`, id, q.Profile.String()))}, nil
	})

	for _, tc := range []struct{ profile, want string }{
		{"compact", "COMPACT"}, {"summary", "SUMMARY"}, {"errors", "ERRORS"},
	} {
		result, readErr := client.Read(t.Context(), domain.TraceRead{TraceID: "0123456789ABCDEF0123456789ABCDEF", Profile: &tc.profile})
		require.NoError(t, readErr)
		assert.Contains(t, string(result), tc.want)
	}
	for i, want := range []string{"invalid", "invalid", "not found", "response exceeds 16 MiB", "invalid response from Tempo"} {
		budget := uint32(i + 1)
		result, readErr := client.Read(t.Context(), domain.TraceRead{TraceID: id, MaxBytes: &budget})
		require.ErrorContains(t, readErr, want)
		assert.Empty(t, result)
	}
}

func TestClientForwardsExactFilters(t *testing.T) {
	client := testClient(t, func(_ context.Context, request any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
		q := request.(*v1.SearchTracesRequest)
		assert.Equal(t, "checkout", q.ServiceName)
		assert.Equal(t, "POST /orders", q.OperationName)
		assert.Equal(t, uint32(5), q.Limit)
		assert.Equal(t, time.Millisecond, q.MinDuration.AsDuration())
		assert.Equal(t, 48*time.Hour, q.To.AsTime().Sub(q.From.AsTime()))
		assert.Equal(t, map[string]string{"docker.swarm.service.name": "api_checkout"}, q.ResourceAttributes)
		assert.Equal(t, map[string]string{"error.type": "23502", "http.response.status_code": "500", "retry": "false"}, q.SpanAttributes)
		assert.Equal(t, map[string]string{"http.response.status_code": "int", "retry": "bool"}, q.SpanAttributeTypes)
		assert.True(t, q.ErrorsOnly)
		return &v1.SearchTracesResponse{Completeness: v1.Completeness_PARTIAL}, nil
	})
	n := uint32(5)
	result, err := client.Search(t.Context(), domain.TraceSearch{
		ServiceName: "checkout", OperationName: "POST /orders", From: time.Unix(60, 0), To: time.Unix(60, 0).Add(48 * time.Hour),
		Limit: &n, MinDuration: "1ms", ErrorsOnly: true,
		SpanAttributes:     map[string]json.RawMessage{"error.type": []byte(`"23502"`), "http.response.status_code": []byte("500"), "retry": []byte("false")},
		ResourceAttributes: map[string]json.RawMessage{"docker.swarm.service.name": []byte(`"api_checkout"`)},
	})
	require.NoError(t, err)
	assert.Contains(t, string(result), `"traces":[]`)
	assert.Contains(t, string(result), "PARTIAL")
	assert.Contains(t, string(result), "api_checkout")
	assert.Contains(t, string(result), "23502")
}

func TestClientRejectsUncorrelatedDetails(t *testing.T) {
	const traceID, requested, other = "0123456789abcdef0123456789abcdef", "1111111111111111", "2222222222222222"
	for _, tc := range []struct {
		name, spans string
		missing     []string
		valid       bool
	}{
		{"selected", `[{"span_id":"` + requested + `"}]`, nil, true},
		{"missing", "[]", []string{requested}, true},
		{"different span", `[{"span_id":"` + other + `","operation":"private-marker"}]`, nil, false},
		{"wrong missing id", "[]", []string{other}, false},
		{"unaccounted", "[]", nil, false},
		{"both found and missing", `[{"span_id":"` + requested + `"}]`, []string{requested}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testClient(t, func(_ context.Context, _ any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
				return &v1.GetSpanDetailsResponse{
					Json: []byte(`{"trace_id":"` + traceID + `","spans":` + tc.spans + `}`), MissingSpanIds: tc.missing,
				}, nil
			})
			body, err := client.Read(t.Context(), domain.TraceRead{TraceID: traceID, SpanIDs: []string{requested}})
			if tc.valid {
				require.NoError(t, err)
				assert.Contains(t, string(body), requested)
				return
			}
			require.ErrorIs(t, err, errInvalidResponse)
			assert.Empty(t, body)
		})
	}
}

func TestClientRejectsMisleadingCoverage(t *testing.T) {
	const traceID = "0123456789abcdef0123456789abcdef"
	client := testClient(t, func(_ context.Context, _ any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
		return &v1.GetCompressedTraceResponse{
			Json:         []byte(`{"trace_id":"` + traceID + `","completeness":"complete","truncated":false}`),
			Completeness: v1.Completeness_PARTIAL, Truncated: true,
		}, nil
	})
	body, err := client.Read(t.Context(), domain.TraceRead{TraceID: traceID})
	require.ErrorIs(t, err, errInvalidResponse)
	assert.Empty(t, body)
}

func TestClientRejectsResponsesOverRequestedLimit(t *testing.T) {
	client := testClient(t, func(_ context.Context, req any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
		switch req.(type) {
		case *v1.ListServicesRequest:
			return &v1.ListServicesResponse{Services: []string{"s1", "s2"}}, nil
		case *v1.ListOperationsRequest:
			return &v1.ListOperationsResponse{Operations: []string{"op1", "op2"}}, nil
		case *v1.SearchTracesRequest:
			return &v1.SearchTracesResponse{Traces: []*v1.TraceSummary{{}, {}}}, nil
		default:
			return nil, status.Error(codes.Unimplemented, "unexpected")
		}
	})
	n := uint32(1)
	_, err := client.Services(t.Context(), &n, 0)
	assert.ErrorIs(t, err, errInvalidResponse)
	_, err = client.Operations(t.Context(), "s1", &n, 0)
	assert.ErrorIs(t, err, errInvalidResponse)
	_, err = client.Search(t.Context(), domain.TraceSearch{ServiceName: "s1", From: time.Unix(1, 0), To: time.Unix(2, 0), Limit: &n})
	assert.ErrorIs(t, err, errInvalidResponse)
}
