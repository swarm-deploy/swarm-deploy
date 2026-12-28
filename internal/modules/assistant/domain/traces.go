package domain

import "time"

const (
	// MaxTraceResults bounds a discovery or search result.
	MaxTraceResults = 100
	// MaxTraceBytes bounds the JSON sent to the model.
	MaxTraceBytes = 1 << 20
	// MaxTraceSpanIDs bounds one detail lookup.
	MaxTraceSpanIDs = 16
)

// TraceSearch selects candidate traces by attributes of one matching span.
type TraceSearch struct {
	// ServiceName is the exact OTel service.name.
	ServiceName string `json:"service_name"`
	// From is the UTC window start.
	From time.Time `json:"from"`
	// To is the UTC window end.
	To time.Time `json:"to"`
	// OperationName optionally selects an exact operation.
	OperationName string `json:"operation_name,omitempty"`
	// ErrorsOnly requires an ERROR span when true.
	ErrorsOnly bool `json:"errors_only,omitempty"`
	// MinDuration filters total trace duration, e.g. 10ms.
	MinDuration string `json:"min_duration,omitempty"`
	// ResourceAttributes matches exact resource values.
	ResourceAttributes map[string]string `json:"resource_attributes,omitempty"`
	// SpanAttributes matches exact span values.
	SpanAttributes map[string]string `json:"span_attributes,omitempty"`
	// Limit bounds candidate count.
	Limit *uint32 `json:"limit,omitempty"`
}

// TraceRead selects either a compressed view or specific original span IDs.
type TraceRead struct {
	// TraceID is a nonzero 32-digit hexadecimal ID.
	TraceID string `json:"trace_id"`
	// Profile defaults to compact.
	Profile *string `json:"profile"`
	// MaxBytes bounds the compressed JSON only.
	MaxBytes *uint32 `json:"max_bytes"`
	// SpanIDs selects details instead of compression.
	SpanIDs []string `json:"span_ids"`
}
