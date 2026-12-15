package logparser

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupEntries(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, a, b string
		same       bool
	}{
		{
			"json order and correlation fields",
			`{"msg":"done","request_id":"a","duration_ms":42,"ctx":{"a":1,"b":2}}`,
			`{"ctx":{"b":2,"a":1},"duration_ms":12,"request_id":"b","msg":"done"}`, true,
		},
		{"optional correlation field", "msg=ready", "msg=ready request_id=abc", true},
		{"request header", "msg=done x-request-id=a", "msg=done X-Request-ID=b", true},
		{"request aliases", `{"msg":"done","request.id":"a"}`, `{"msg":"done","request-id":"b"}`, true},
		{"correlation header", "msg=done X-Correlation-ID=a", "msg=done correlation_id=b", true},
		{"trace and span", "msg=done trace-id=a span-id=b", "msg=done traceId=c span.id=d", true},
		{"timing", "msg=done durationMs=1 elapsed-ms=2", "msg=done duration_ms=3 elapsed_ms=4", true},
		{"different field names", "msg=done status=500", "msg=done code=500", false},
		{"different nested status", `{"msg":"done","ctx":{"status":200}}`, `{"msg":"done","ctx":{"status":500}}`, false},
		{"request ID source", "msg=done request_id_source=a", "msg=done request_id_source=b", false},
		{"different service", "msg=done x-request-id=a service_id=1", "msg=done x-request-id=b service_id=2", false},
		{"logfmt", "level=warn msg=slow trace_id=a", "level=warn msg=slow trace_id=b", true},
		{"no message key", "status=500 span_id=a", "span_id=b status=500", true},
		{"different severity", "level=warn msg=slow", "level=error msg=slow", false},
		{"different error", "msg=failed error=refused", "msg=failed error=timeout", false},
		{"different status", "msg=done status=200", "msg=done status=500", false},
		{"different code", "task abc exited with code 1", "task abc exited with code 137", false},
		{"different port", "dial 10.1.1.1:8080", "dial 10.1.1.2:9090", false},
		{"different cause", "dial 10.1.1.1:80 connection refused", "dial 10.1.1.2:80 connection reset", false},
		{"variable addresses", "dial 10.1.1.1:80", "dial 10.1.1.2:80", true},
		{"timestamp", "2026-03-04 12:00:00 ERROR failed", "2026-03-04 12:00:01 ERROR failed", true},
		{"uuid", "request aa7553d2-8b05-4e38-8bb4-a9c082abac50", "request 22445566-8b05-4e38-8bb4-a9c082abac51", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			parser := NewParser()
			first := time.Unix(1, 0).UTC()
			last := first.Add(time.Minute)
			entries := []Entry{
				parser.Parse(RawEntry{Timestamp: last, Message: tc.b}),
				parser.Parse(RawEntry{Timestamp: first, Message: tc.a}),
			}
			groups := GroupEntries(entries)
			if !tc.same {
				require.Len(t, groups, 2)
				assert.Equal(t, tc.b, groups[0].Example.RawMessage)
				return
			}
			require.Len(t, groups, 1)
			assert.Equal(t, 2, groups[0].Count)
			assert.Equal(t, first, groups[0].FirstSeen)
			assert.Equal(t, parser.Parse(RawEntry{Timestamp: last, Message: tc.b}), groups[0].Example)
		})
	}
}

func TestGroupEntriesKeepsStreamsSeparate(t *testing.T) {
	t.Parallel()
	assert.Empty(t, GroupEntries(nil))
	assert.Len(t, GroupEntries([]Entry{{Stream: "stdout", Message: "done"}, {Stream: "stderr", Message: "done"}}), 2)
}
