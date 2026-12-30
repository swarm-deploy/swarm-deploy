package tracing

import (
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

func FailSpan(span trace.Span, err error) {
	span.RecordError(err) //nolint:forbidigo // FailSpan owns error recording for all spans.
	span.SetStatus(codes.Error, err.Error())
}
