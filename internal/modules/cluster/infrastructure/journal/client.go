// Package journal adapts the Node Journal gRPC read API to the cluster domain.
package journal

import (
	"context"
	"errors"
	"fmt"
	"time"

	metricsv1 "github.com/swarm-deploy/node-journal/pkg/grpc-api/nodejournal/metrics/v1"
	nodejournalv1 "github.com/swarm-deploy/node-journal/pkg/grpc-api/nodejournal/v1"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const requestTimeout = 10 * time.Second

// Client reads Docker events from a trusted-network Node Journal endpoint.
type Client struct {
	connection *grpc.ClientConn
	reader     nodejournalv1.JournalReadServiceClient
	profiles   metricsv1.ResourceProfileServiceClient
	storage    metricsv1.StorageProfileServiceClient
}

var _ domain.JournalReader = (*Client)(nil)

// NewClient creates a reusable Node Journal gRPC client.
func NewClient(endpoint string) (*Client, error) {
	connection, err := grpc.NewClient(endpoint, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("create node journal client: %w", err)
	}
	return &Client{
		connection: connection,
		reader:     nodejournalv1.NewJournalReadServiceClient(connection),
		profiles:   metricsv1.NewResourceProfileServiceClient(connection),
		storage:    metricsv1.NewStorageProfileServiceClient(connection),
	}, nil
}

// Close releases the underlying gRPC connection.
func (c *Client) Close() error {
	return c.connection.Close()
}

// SearchEvents reads one filtered timeline page.
func (c *Client) SearchEvents(ctx context.Context, query domain.JournalQuery) (domain.JournalEventPage, error) {
	requestCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	sortOrder := nodejournalv1.SortOrder_SORT_ORDER_DESC
	if query.Ascending {
		sortOrder = nodejournalv1.SortOrder_SORT_ORDER_ASC
	}
	var to *timestamppb.Timestamp
	if query.To != nil {
		to = timestamppb.New(*query.To)
	}
	response, err := c.reader.SearchEvents(requestCtx, &nodejournalv1.SearchEventsRequest{
		From:            timestamppb.New(query.From),
		To:              to,
		NodeIds:         query.NodeIDs,
		StackNames:      query.StackNames,
		ServiceNames:    query.ServiceNames,
		TaskIds:         query.TaskIDs,
		ObjectTypes:     query.ObjectTypes,
		MinimumSeverity: toProtoSeverity(query.MinimumSeverity),
		SortOrder:       sortOrder,
		Limit:           uint32(query.Limit), //nolint:gosec // OpenAPI bounds the page size to 1..1000.
		PageToken:       query.Cursor,
	})
	if err != nil {
		return domain.JournalEventPage{}, mapError(err)
	}

	events := make([]domain.JournalEvent, 0, len(response.GetEvents()))
	for _, event := range response.GetEvents() {
		converted, conversionErr := fromProtoEvent(event)
		if conversionErr != nil {
			return domain.JournalEventPage{}, conversionErr
		}
		events = append(events, converted)
	}
	return domain.JournalEventPage{Events: events, NextCursor: response.GetNextPageToken()}, nil
}

// GetEvent reads one complete event.
func (c *Client) GetEvent(ctx context.Context, id string) (domain.JournalEvent, error) {
	requestCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	response, err := c.reader.GetEvent(requestCtx, &nodejournalv1.GetEventRequest{Id: id})
	if err != nil {
		return domain.JournalEvent{}, mapError(err)
	}
	return fromProtoEvent(response.GetEvent())
}

func toProtoSeverity(value domain.JournalSeverity) nodejournalv1.Severity {
	switch value {
	case domain.JournalSeverityInfo:
		return nodejournalv1.Severity_SEVERITY_INFO
	case domain.JournalSeverityWarning:
		return nodejournalv1.Severity_SEVERITY_WARNING
	case domain.JournalSeverityError:
		return nodejournalv1.Severity_SEVERITY_ERROR
	case domain.JournalSeverityCritical:
		return nodejournalv1.Severity_SEVERITY_CRITICAL
	default:
		return nodejournalv1.Severity_SEVERITY_UNSPECIFIED
	}
}

func fromProtoSeverity(value nodejournalv1.Severity) (domain.JournalSeverity, error) {
	switch value {
	case nodejournalv1.Severity_SEVERITY_UNSPECIFIED:
		return "", fmt.Errorf("node journal returned unspecified severity")
	case nodejournalv1.Severity_SEVERITY_INFO:
		return domain.JournalSeverityInfo, nil
	case nodejournalv1.Severity_SEVERITY_WARNING:
		return domain.JournalSeverityWarning, nil
	case nodejournalv1.Severity_SEVERITY_ERROR:
		return domain.JournalSeverityError, nil
	case nodejournalv1.Severity_SEVERITY_CRITICAL:
		return domain.JournalSeverityCritical, nil
	default:
		return "", fmt.Errorf("node journal returned unsupported severity %d", value)
	}
}

func fromProtoEvent(source *nodejournalv1.Event) (domain.JournalEvent, error) {
	if source == nil || source.GetEvent() == nil {
		return domain.JournalEvent{}, errors.New("node journal returned an empty event")
	}
	item := source.GetEvent()
	if item.GetOccurredAt() == nil || !item.GetOccurredAt().IsValid() ||
		source.GetReceivedAt() == nil || !source.GetReceivedAt().IsValid() {
		return domain.JournalEvent{}, errors.New("node journal returned an invalid timestamp")
	}
	severity, err := fromProtoSeverity(source.GetSeverity())
	if err != nil {
		return domain.JournalEvent{}, err
	}
	attributes := make(map[string]string, len(item.GetAttributes()))
	for key, value := range item.GetAttributes() {
		attributes[key] = value
	}
	return domain.JournalEvent{
		ID: source.GetId(), ProducerID: source.GetProducerId(), NodeID: source.GetNodeId(),
		Sequence: item.GetSequence(), OccurredAt: item.GetOccurredAt().AsTime(), ReceivedAt: source.GetReceivedAt().AsTime(),
		Source: item.GetSource(), Scope: item.GetScope(), ObjectType: item.GetObjectType(), Action: item.GetAction(),
		ActorID: item.GetActorId(), ActorName: item.GetActorName(), StackName: item.GetStackName(),
		ServiceName: item.GetServiceName(), TaskID: item.GetTaskId(), TaskName: item.GetTaskName(),
		ContainerID: item.GetContainerId(), Image: item.GetImage(), ExitCode: item.ExitCode,
		Attributes: attributes,
		Severity:   severity, SeverityReason: source.GetSeverityReason(), Classifier: source.GetClassifier(),
	}, nil
}

func mapError(err error) error {
	switch status.Code(err) {
	case codes.NotFound:
		return fmt.Errorf("%w: %v", domain.ErrJournalEventNotFound, err)
	case codes.InvalidArgument, codes.FailedPrecondition:
		return fmt.Errorf("%w: %v", domain.ErrJournalQueryInvalid, err)
	case codes.Canceled:
		return context.Canceled
	case codes.DeadlineExceeded:
		return context.DeadlineExceeded
	case codes.Unavailable, codes.ResourceExhausted:
		return fmt.Errorf("%w: %v", domain.ErrJournalUnavailable, err)
	case codes.OK, codes.Unknown, codes.AlreadyExists, codes.PermissionDenied, codes.Aborted, codes.OutOfRange,
		codes.Unimplemented, codes.Internal, codes.DataLoss, codes.Unauthenticated:
		return fmt.Errorf("read node journal: %w", err)
	}
	return fmt.Errorf("read node journal: %w", err)
}
