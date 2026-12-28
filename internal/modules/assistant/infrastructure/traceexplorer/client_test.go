package traceexplorer

import (
	"context"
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

func TestClientProfilesAndSafeFailures(t *testing.T) {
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
			return nil, status.Error(codes.NotFound, "sensitive")
		case 4:
			return nil, status.Error(codes.ResourceExhausted, "sensitive")
		case 5:
			return nil, status.Error(codes.Unavailable, "sensitive")
		}
		return &v1.GetCompressedTraceResponse{Json: []byte(fmt.Sprintf(`{"trace_id":"%s","profile":"%s"}`, id, q.Profile.String()))}, nil
	})

	for _, tc := range []struct{ profile, want string }{
		{"compact", "COMPACT"}, {"summary", "SUMMARY"}, {"errors", "ERRORS"},
	} {
		result, readErr := client.Read(t.Context(), domain.TraceRead{TraceID: "0123456789ABCDEF0123456789ABCDEF", Profile: &tc.profile})
		require.NoError(t, readErr)
		assert.Contains(t, string(result), tc.want)
	}
	for i, want := range []string{"invalid", "invalid", "not found", "limit", "unavailable"} {
		budget := uint32(i + 1)
		result, readErr := client.Read(t.Context(), domain.TraceRead{TraceID: id, MaxBytes: &budget})
		require.ErrorContains(t, readErr, want)
		assert.Empty(t, result)
		assert.NotContains(t, readErr.Error(), "sensitive")
	}
}

func TestClientForwardsExactFilters(t *testing.T) {
	client := testClient(t, func(_ context.Context, request any, _ *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
		q := request.(*v1.SearchTracesRequest)
		assert.Equal(t, "checkout", q.ServiceName)
		assert.Equal(t, "POST /orders", q.OperationName)
		assert.Equal(t, uint32(5), q.Limit)
		assert.Equal(t, time.Millisecond, q.MinDuration.AsDuration())
		assert.Equal(t, time.Minute, q.To.AsTime().Sub(q.From.AsTime()))
		assert.Equal(t, map[string]string{"docker.swarm.service.name": "api_checkout"}, q.ResourceAttributes)
		assert.Equal(t, map[string]string{"error.type": "23502"}, q.SpanAttributes)
		assert.True(t, q.ErrorsOnly)
		return &v1.SearchTracesResponse{Completeness: v1.Completeness_PARTIAL}, nil
	})
	n := uint32(5)
	result, err := client.Search(t.Context(), domain.TraceSearch{
		ServiceName: "checkout", OperationName: "POST /orders", From: time.Unix(60, 0), To: time.Unix(120, 0),
		Limit: &n, MinDuration: "1ms", ErrorsOnly: true,
		SpanAttributes:     map[string]string{"error.type": "23502"},
		ResourceAttributes: map[string]string{"docker.swarm.service.name": "api_checkout"},
	})
	require.NoError(t, err)
	assert.Contains(t, string(result), `"traces":[]`)
	assert.Contains(t, string(result), "PARTIAL")
	assert.Contains(t, string(result), "api_checkout")
	assert.Contains(t, string(result), "23502")
}
