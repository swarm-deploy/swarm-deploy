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
		{
			"swarm HTTP timings",
			`{"msg":"request handled","x-request-id":"abc","req_status":200,"latency":20000}`,
			`{"msg":"request handled","x-request-id":"def","req_status":200,"latency":30000}`, true,
		},
		{
			"pipeline retries",
			`{"msg":"[gopipe] step failed","pipeline.run_id":"a","pipeline.step_name":"apply","err":"timeout"}`,
			`{"msg":"[gopipe] step failed","pipeline.run_id":"b","pipeline.step_name":"apply","err":"timeout"}`, true,
		},
		{
			"different pipeline steps",
			"msg=failed pipeline.run_id=a pipeline.step_name=apply err=timeout",
			"msg=failed pipeline.run_id=b pipeline.step_name=wait err=timeout", false,
		},
		{
			"different HTTP targets",
			"msg=handled req_uri=/api/v1/stacks/a latency=10",
			"msg=handled req_uri=/api/v1/stacks/b latency=12", false,
		},
		{
			"Go timestamp",
			"2026/12/15 23:28:30 INFO [controller] run sync reason=interval",
			"2026/12/15 23:28:34 INFO [controller] run sync reason=interval", true,
		},
		{"timing", "msg=done durationMs=1 elapsed-ms=2", "msg=done duration_ms=3 elapsed_ms=4", true},
		{"different field names", "msg=done status=500", "msg=done code=500", false},
		{"different nested status", `{"msg":"done","ctx":{"status":200}}`, `{"msg":"done","ctx":{"status":500}}`, false},
		{
			"nested objects in arrays",
			`{"msg":"done","hops":[{"ok":true,"error":null},"a\"b"]}`,
			`{"msg":"done","hops":[{"error":null,"ok":true},"a\u0022b"]}`, true,
		},
		{
			"nested request IDs remain significant",
			`{"msg":"done","ctx":{"request_id":"a"}}`,
			`{"msg":"done","ctx":{"request_id":"b"}}`, false,
		},
		{
			"large integers",
			`{"msg":"done","seq":9007199254740992}`,
			`{"msg":"done","seq":9007199254740993}`, false,
		},
		{"number and string", `{"msg":"done","x":1}`, `{"msg":"done","x":"1"}`, false},
		{"bool and string", `{"msg":"done","x":true}`, `{"msg":"done","x":"true"}`, false},
		{"null and string", `{"msg":"done","x":null}`, `{"msg":"done","x":"null"}`, false},
		{"array boundaries", `{"msg":"done","x":[1,23]}`, `{"msg":"done","x":[12,3]}`, false},
		{"array order", `{"msg":"done","x":[1,2]}`, `{"msg":"done","x":[2,1]}`, false},
		{"empty containers", `{"msg":"done","x":[]}`, `{"msg":"done","x":{}}`, false},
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

func TestGroupEntriesFallsBackToRawMessage(t *testing.T) {
	t.Parallel()
	attrs := map[string]any{"ctx": []any{map[string]any{"other": make(chan int)}}}
	entries := []Entry{
		{Message: "done", RawMessage: "first", Attributes: attrs},
		{Message: "done", RawMessage: "second", Attributes: attrs},
	}
	assert.Len(t, GroupEntries(entries), 2)
}

func BenchmarkEntryKey(b *testing.B) {
	for _, tc := range []struct{ name, line string }{
		{"logfmt", "msg=done request_id=a method=GET path=/ready status=200"},
		{"flat", `{"msg":"done","request_id":"a","path":"/ready","status":200,"cached":true}`},
		{"nested", `{"msg":"done","request_id":"a","ctx":{"region":"eu","hops":[1,2],"status":200},"cached":true}`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			entry := NewParser().Parse(RawEntry{Message: tc.line})
			b.ReportAllocs()
			for b.Loop() {
				entryKey(entry)
			}
		})
	}
}
