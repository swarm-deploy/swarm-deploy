package journal

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	nodejournalv1 "github.com/swarm-deploy/node-journal/pkg/grpc-api/nodejournal/v1"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type journalServer struct {
	nodejournalv1.UnimplementedJournalReadServiceServer
	search func(context.Context, *nodejournalv1.SearchEventsRequest) (*nodejournalv1.SearchEventsResponse, error)
	get    func(context.Context, *nodejournalv1.GetEventRequest) (*nodejournalv1.GetEventResponse, error)
}

func (s *journalServer) SearchEvents(
	ctx context.Context,
	request *nodejournalv1.SearchEventsRequest,
) (*nodejournalv1.SearchEventsResponse, error) {
	return s.search(ctx, request)
}

func (s *journalServer) GetEvent(
	ctx context.Context,
	request *nodejournalv1.GetEventRequest,
) (*nodejournalv1.GetEventResponse, error) {
	return s.get(ctx, request)
}

func newTestClient(t *testing.T, server nodejournalv1.JournalReadServiceServer) *Client {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	grpcServer := grpc.NewServer()
	nodejournalv1.RegisterJournalReadServiceServer(grpcServer, server)
	go func() { _ = grpcServer.Serve(listener) }()
	t.Cleanup(grpcServer.Stop)

	connection, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, connection.Close()) })
	return &Client{connection: connection, reader: nodejournalv1.NewJournalReadServiceClient(connection)}
}

func TestClientSearchEventsMapsContract(t *testing.T) {
	from := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	eventAt := from.Add(time.Hour)
	exitCode := int32(137)
	server := &journalServer{
		search: func(_ context.Context, request *nodejournalv1.SearchEventsRequest) (*nodejournalv1.SearchEventsResponse, error) {
			assert.Equal(t, []string{"node-1"}, request.GetNodeIds())
			assert.Equal(t, []string{"task-1"}, request.GetTaskIds())
			assert.Equal(t, nodejournalv1.Severity_SEVERITY_WARNING, request.GetMinimumSeverity())
			assert.Equal(t, uint32(50), request.GetLimit())
			return &nodejournalv1.SearchEventsResponse{
				Events: []*nodejournalv1.Event{{
					Id: "event", ProducerId: "producer", NodeId: "node-1", ReceivedAt: timestamppb.New(eventAt.Add(time.Second)),
					Event: &nodejournalv1.IncomingEvent{
						Sequence: 4, OccurredAt: timestamppb.New(eventAt), Source: "docker_events", Scope: "local",
						ObjectType: "container", Action: "die", ActorId: "container", ActorName: "postgres.1",
						StackName: "infra", ServiceName: "postgres", ExitCode: &exitCode,
						Attributes: map[string]string{"reason": "oom_killed"},
					},
					Severity: nodejournalv1.Severity_SEVERITY_ERROR, SeverityReason: "container_exit_non_zero",
					Classifier: "docker-events/v1",
				}},
				NextPageToken: "next",
			}, nil
		},
		get: func(context.Context, *nodejournalv1.GetEventRequest) (*nodejournalv1.GetEventResponse, error) {
			return nil, status.Error(codes.NotFound, "not found")
		},
	}
	client := newTestClient(t, server)

	page, err := client.SearchEvents(t.Context(), domain.JournalQuery{
		From: from, NodeIDs: []string{"node-1"}, TaskIDs: []string{"task-1"},
		MinimumSeverity: domain.JournalSeverityWarning, Limit: 50,
	})
	require.NoError(t, err)
	require.Len(t, page.Events, 1)
	assert.Equal(t, domain.JournalSeverityError, page.Events[0].Severity)
	assert.Equal(t, int32(137), *page.Events[0].ExitCode)
	assert.Equal(t, "next", page.NextCursor)
}

func TestClientMapsNotFound(t *testing.T) {
	server := &journalServer{
		search: func(context.Context, *nodejournalv1.SearchEventsRequest) (*nodejournalv1.SearchEventsResponse, error) {
			return nil, status.Error(codes.InvalidArgument, "invalid")
		},
		get: func(context.Context, *nodejournalv1.GetEventRequest) (*nodejournalv1.GetEventResponse, error) {
			return nil, status.Error(codes.NotFound, "not found")
		},
	}
	client := newTestClient(t, server)

	_, err := client.GetEvent(t.Context(), "missing")
	assert.ErrorIs(t, err, domain.ErrJournalEventNotFound)
	_, err = client.SearchEvents(t.Context(), domain.JournalQuery{From: time.Now(), Limit: 10})
	assert.ErrorIs(t, err, domain.ErrJournalQueryInvalid)
}

func TestClientSearchEventsUpperBoundAndOrder(t *testing.T) {
	for _, ascending := range []bool{false, true} {
		t.Run(fmt.Sprint(ascending), func(t *testing.T) {
			from := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
			to := from.Add(time.Minute)
			server := &journalServer{search: func(_ context.Context, request *nodejournalv1.SearchEventsRequest) (*nodejournalv1.SearchEventsResponse, error) {
				assert.Equal(t, from, request.GetFrom().AsTime())
				require.NotNil(t, request.To)
				assert.Equal(t, to, request.To.AsTime())
				expected := nodejournalv1.SortOrder_SORT_ORDER_DESC
				if ascending {
					expected = nodejournalv1.SortOrder_SORT_ORDER_ASC
				}
				assert.Equal(t, expected, request.GetSortOrder())
				assert.Equal(t, []string{"prod"}, request.GetStackNames())
				assert.Equal(t, []string{"prod_api"}, request.GetServiceNames())
				return &nodejournalv1.SearchEventsResponse{}, nil
			}}
			_, err := newTestClient(t, server).SearchEvents(t.Context(), domain.JournalQuery{From: from, To: &to,
				Ascending: ascending, StackNames: []string{"prod"}, ServiceNames: []string{"prod_api"}, Limit: 100})
			require.NoError(t, err)
		})
	}
}

func TestClientMapsNodeEvents(t *testing.T) {
	for _, tc := range []struct {
		action     string
		severity   nodejournalv1.Severity
		expected   domain.JournalSeverity
		attributes map[string]string
	}{
		{"disconnected", nodejournalv1.Severity_SEVERITY_ERROR, domain.JournalSeverityError, map[string]string{"previous_status": "ready", "status": "down"}},
		{"connected", nodejournalv1.Severity_SEVERITY_INFO, domain.JournalSeverityInfo, map[string]string{"previous_status": "down", "status": "ready"}},
		{"removed", nodejournalv1.Severity_SEVERITY_INFO, domain.JournalSeverityInfo, map[string]string{}},
	} {
		t.Run(tc.action, func(t *testing.T) {
			now := time.Now()
			sourceID := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
			server := &journalServer{search: func(_ context.Context, request *nodejournalv1.SearchEventsRequest) (*nodejournalv1.SearchEventsResponse, error) {
				assert.Equal(t, []string{"worker"}, request.GetNodeIds())
				assert.Equal(t, []string{"node"}, request.GetObjectTypes())
				return &nodejournalv1.SearchEventsResponse{Events: []*nodejournalv1.Event{{
					Id: "event", ProducerId: "manager-producer", NodeId: "worker", ReceivedAt: timestamppb.New(now),
					Event: &nodejournalv1.IncomingEvent{OccurredAt: timestamppb.New(now), Scope: "swarm", ObjectType: "node",
						Action: tc.action, ActorId: "worker", Attributes: tc.attributes, SourceEventId: &sourceID},
					Severity: tc.severity, SeverityReason: "node_" + tc.action,
				}}}, nil
			}}
			page, err := newTestClient(t, server).SearchEvents(t.Context(), domain.JournalQuery{
				From: now.Add(-time.Hour), NodeIDs: []string{"worker"}, ObjectTypes: []string{"node"}, Limit: 10,
			})
			require.NoError(t, err)
			require.Len(t, page.Events, 1)
			event := page.Events[0]
			assert.Equal(t, "worker", event.NodeID)
			assert.Equal(t, "manager-producer", event.ProducerID)
			assert.Equal(t, tc.expected, event.Severity)
			assert.Equal(t, "node_"+tc.action, event.SeverityReason)
			assert.Equal(t, tc.attributes, event.Attributes)
		})
	}
}
