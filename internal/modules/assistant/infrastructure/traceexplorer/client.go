// Package traceexplorer adapts the read-only Trace Explorer API for assistant tools.
package traceexplorer

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	v1 "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	timeout      = 10 * time.Second
	defaultLimit = 10
)

var errInvalidResponse = errors.New("invalid or oversized Trace Explorer response")

// Client reuses one lazy plaintext connection on a trusted network.
type Client struct {
	conn *grpc.ClientConn
	api  v1.TraceReadServiceClient
}

// NewClient does not wait for the service to become available.
func NewClient(endpoint string) (*Client, error) {
	const grpcLimit = 16 << 20
	const requestLimit = 64 << 10
	conn, err := grpc.NewClient(endpoint, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(grpcLimit), grpc.MaxCallSendMsgSize(requestLimit)))
	if err != nil {
		return nil, fmt.Errorf("initialize trace explorer: %w", err)
	}
	return &Client{conn: conn, api: v1.NewTraceReadServiceClient(conn)}, nil
}

// Close releases the connection.
func (c *Client) Close() error { return c.conn.Close() }

func readError(err error) error {
	if status.Code(err) == codes.Canceled {
		return context.Canceled
	}
	if status.Code(err) == codes.DeadlineExceeded {
		return context.DeadlineExceeded
	}
	return fmt.Errorf("trace explorer: %w", err)
}

func pageLimit(limit *uint32) (uint32, error) {
	if limit == nil {
		return defaultLimit, nil
	}
	if *limit == 0 {
		return 0, errors.New("limit must be positive")
	}
	return *limit, nil
}

func object(fields map[string]any) (jsontext.Value, error) {
	b, err := json.Marshal(fields)
	if err != nil || len(b) > domain.MaxTraceBytes {
		return nil, errInvalidResponse
	}
	return b, nil
}

// Services lists bounded OTel service names.
func (c *Client) Services(ctx context.Context, limit *uint32, offset uint32) (jsontext.Value, error) {
	n, err := pageLimit(limit)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := c.api.ListServices(ctx, &v1.ListServicesRequest{Limit: n, Offset: offset})
	if err != nil {
		return nil, readError(err)
	}
	if len(r.Services) > int(n) {
		return nil, errInvalidResponse
	}
	return object(map[string]any{"services": r.Services, "completeness": r.Completeness.String()})
}

// Operations lists OTel operations for one service.
func (c *Client) Operations(ctx context.Context, name string, limit *uint32, offset uint32) (jsontext.Value, error) {
	n, err := pageLimit(limit)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("service_name required")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := c.api.ListOperations(ctx, &v1.ListOperationsRequest{ServiceName: name, Limit: n, Offset: offset})
	if err != nil {
		return nil, readError(err)
	}
	if len(r.Operations) > int(n) {
		return nil, errInvalidResponse
	}
	return object(map[string]any{
		"service_name": name, "operations": r.Operations, "completeness": r.Completeness.String(),
	})
}

// Search applies exact filters without following candidate IDs.
func (c *Client) Search(ctx context.Context, q domain.TraceSearch) (jsontext.Value, error) {
	n, err := pageLimit(q.Limit)
	if err != nil {
		return nil, err
	}
	q.Limit = &n
	q.From, q.To = q.From.UTC(), q.To.UTC()
	if strings.TrimSpace(q.ServiceName) == "" || q.From.IsZero() || q.To.IsZero() ||
		!q.To.After(q.From) {
		return nil, errors.New("service_name and increasing from/to required")
	}
	req := &v1.SearchTracesRequest{
		ServiceName: q.ServiceName, From: timestamppb.New(q.From), To: timestamppb.New(q.To),
		OperationName: q.OperationName, ErrorsOnly: q.ErrorsOnly, Limit: n,
	}
	req.ResourceAttributes, req.ResourceAttributeTypes, err = v1.AttributeFilters(q.ResourceAttributes)
	if err != nil {
		return nil, fmt.Errorf("resource_attributes: %w", err)
	}
	req.SpanAttributes, req.SpanAttributeTypes, err = v1.AttributeFilters(q.SpanAttributes)
	if err != nil {
		return nil, fmt.Errorf("span_attributes: %w", err)
	}
	if q.MinDuration != "" {
		d, parseErr := time.ParseDuration(q.MinDuration)
		if parseErr != nil || d <= 0 {
			return nil, errors.New("min_duration must be positive, e.g. 10ms")
		}
		req.MinDuration = durationpb.New(d)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := c.api.SearchTraces(ctx, req)
	if err != nil {
		return nil, readError(err)
	}
	if len(r.Traces) > int(n) {
		return nil, errInvalidResponse
	}
	traces := make([]jsontext.Value, 0, len(r.Traces))
	for _, item := range r.Traces {
		value, marshalErr := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(item)
		if marshalErr != nil {
			return nil, errInvalidResponse
		}
		traces = append(traces, value)
	}
	return object(map[string]any{"traces": traces, "filters": q, "completeness": r.Completeness.String()})
}

// Read selects one compressed read or one detail request by original IDs.
func (c *Client) Read(ctx context.Context, q domain.TraceRead) (jsontext.Value, error) {
	id, err := trace.TraceIDFromHex(strings.ToLower(q.TraceID))
	if err != nil {
		return nil, errors.New("invalid trace_id")
	}
	q.TraceID = id.String()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if q.SpanIDs != nil {
		return c.details(ctx, q)
	}
	req := &v1.GetCompressedTraceRequest{TraceId: q.TraceID, Profile: v1.Profile_COMPACT}
	if q.MaxBytes != nil {
		if *q.MaxBytes == 0 || *q.MaxBytes > domain.MaxTraceBytes {
			return nil, errors.New("invalid max_bytes")
		}
		req.MaxBytes = *q.MaxBytes
	}
	if q.Profile != nil {
		switch *q.Profile {
		case "compact":
		case "summary":
			req.Profile = v1.Profile_SUMMARY
		case "errors":
			req.Profile = v1.Profile_ERRORS
		default:
			return nil, errors.New("profile must be compact, summary or errors")
		}
	}
	r, err := c.api.GetCompressedTrace(ctx, req)
	if err != nil {
		return nil, readError(err)
	}
	body := jsontext.Value(r.Json)
	var header struct {
		TraceID      string `json:"trace_id"`
		Completeness string `json:"completeness"`
		Truncated    *bool  `json:"truncated"`
	}
	if len(body) > domain.MaxTraceBytes || req.MaxBytes != 0 && len(body) > int(req.MaxBytes) ||
		json.Unmarshal(body, &header) != nil || header.TraceID != q.TraceID ||
		!strings.EqualFold(header.Completeness, r.Completeness.String()) ||
		header.Truncated == nil || *header.Truncated != r.Truncated {
		return nil, errInvalidResponse
	}
	return body, nil
}

func (c *Client) details(ctx context.Context, q domain.TraceRead) (jsontext.Value, error) {
	if q.MaxBytes != nil || q.Profile != nil || len(q.SpanIDs) == 0 || len(q.SpanIDs) > domain.MaxTraceSpanIDs {
		return nil, errors.New("supply 1..16 span_ids without profile or max_bytes")
	}
	req := &v1.GetSpanDetailsRequest{TraceId: q.TraceID}
	for _, s := range q.SpanIDs {
		id, err := trace.SpanIDFromHex(strings.ToLower(s))
		if err != nil {
			return nil, errors.New("invalid original span ID")
		}
		req.SpanIds = append(req.SpanIds, id.String())
	}
	r, err := c.api.GetSpanDetails(ctx, req)
	if err != nil {
		return nil, readError(err)
	}
	var details struct {
		TraceID string           `json:"trace_id"`
		Spans   []jsontext.Value `json:"spans"`
	}
	if len(r.Json) > domain.MaxTraceBytes || json.Unmarshal(r.Json, &details) != nil || details.TraceID != q.TraceID ||
		!matchesSelection(req.SpanIds, details.Spans, r.MissingSpanIds) {
		return nil, errInvalidResponse
	}
	return object(map[string]any{"trace_id": q.TraceID, "spans": details.Spans,
		"missing_span_ids": r.MissingSpanIds, "completeness": r.Completeness.String()})
}

// The reader must account for each requested ID, either as a span or as missing.
func matchesSelection(ids []string, spans []jsontext.Value, missing []string) bool {
	if spans == nil || len(spans)+len(missing) != len(ids) {
		return false
	}
	remaining := make(map[string]int, len(ids))
	for _, id := range ids {
		remaining[id]++
	}
	for _, raw := range spans {
		var span struct {
			ID string `json:"span_id"`
		}
		if json.Unmarshal(raw, &span) != nil || remaining[span.ID] == 0 {
			return false
		}
		remaining[span.ID]--
	}
	for _, id := range missing {
		if remaining[id] == 0 {
			return false
		}
		remaining[id]--
	}
	return true
}
