package tools

import (
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
)

func TestLogSummaryBoundsEncodedGroups(t *testing.T) {
	t.Parallel()
	parser := logparser.NewParser()
	entries := []logparser.Entry{
		parser.Parse(logparser.RawEntry{Message: `{"level":"error","msg":"connection refused"}`}),
	}
	for i := range 200 {
		entries = append(entries, parser.Parse(logparser.RawEntry{
			Timestamp: time.Unix(int64(i), 0), Message: fmt.Sprintf("ready %d %s", i, strings.Repeat("<&", 20)),
		}))
	}
	summary, truncated := summarizeLogs(entries, false)
	assert.True(t, truncated)
	assert.Equal(t, 201, summary.TotalGroups)
	require.NotEmpty(t, summary.Groups)
	assert.Less(t, len(summary.Groups), summary.TotalGroups)
	assert.Contains(t, summary.Groups[0].Example, "connection refused")
	data, err := json.Marshal(summary, jsonv1.DefaultOptionsV1())
	require.NoError(t, err)
	assert.LessOrEqual(t, len(data), maxLogSummaryBytes)
}

func TestLogSummaryPrioritizesRareFailureSignals(t *testing.T) {
	t.Parallel()
	parser := logparser.NewParser()
	for _, message := range []string{
		"panic: crash", "ERROR cannot connect", "FATAL: database unreachable",
		`{"msg":"query","error":"timeout"}`, `{"msg":"GET","status":500}`, "msg=GET status_code=503",
	} {
		t.Run(message, func(t *testing.T) {
			t.Parallel()
			entries := []logparser.Entry{parser.Parse(logparser.RawEntry{Message: message})}
			for i := range 199 {
				entries = append(entries, parser.Parse(logparser.RawEntry{
					Timestamp: time.Unix(int64(i), 0), Message: fmt.Sprintf("ready %d", i),
				}))
			}
			summary, truncated := summarizeLogs(entries, false)
			require.True(t, truncated)
			require.NotEmpty(t, summary.Groups)
			assert.Equal(t, message, summary.Groups[0].Example)
		})
	}
}

func TestLogSummaryTruncatesOnlyExample(t *testing.T) {
	t.Parallel()
	parser := logparser.NewParser()
	prefix := strings.Repeat("界", maxLogExampleBytes)
	summary, truncated := summarizeLogs([]logparser.Entry{
		parser.Parse(logparser.RawEntry{Message: prefix + " failed"}),
		parser.Parse(logparser.RawEntry{Message: prefix + " recovered"}),
	}, false)
	require.Len(t, summary.Groups, 2)
	assert.True(t, truncated)
	assert.True(t, utf8.ValidString(summary.Groups[0].Example))
	assert.Contains(t, summary.Groups[0].Example, "[truncated]")
}

func TestLogSummaryEmptyWindow(t *testing.T) {
	t.Parallel()
	summary, truncated := summarizeLogs(nil, false)
	assert.False(t, truncated)
	assert.Empty(t, summary.Groups)
	assert.Zero(t, summary.TotalGroups)
}

func TestLogModeValidation(t *testing.T) {
	t.Parallel()
	_, err := parseGetServiceLogsParams(getServiceLogsRequest{StackName: "a", ServiceName: "b", Mode: "bad"})
	require.ErrorContains(t, err, "mode")
	_, err = parseGetTaskLogsParams(getTaskLogsRequest{TaskID: "a", Mode: "bad"})
	require.ErrorContains(t, err, "mode")
}

func TestLogSummaryFallsBackToDockerTime(t *testing.T) {
	t.Parallel()
	entries := parseServiceLogEntries([]string{
		`2026-04-18T12:00:01Z {"ts":1760000000000000000,"level":"error","msg":"socket closed"}`,
		`2026-04-18T12:00:02Z {"level":"warn","msg":"retry"}`,
	})
	summary, truncated := summarizeLogs(entries, false)
	require.False(t, truncated)
	require.Len(t, summary.Groups, 2)
	assert.Equal(t, "2026-04-18T12:00:01Z", summary.Groups[0].LastSeen.Format(time.RFC3339))
	assert.Contains(t, summary.Groups[0].Example, "socket closed")
	assert.Contains(t, summary.Groups[1].Example, "retry")

	// An unencodable sample must not suppress the remaining groups.
	entries[0].Timestamp = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	summary, truncated = summarizeLogs(entries, false)
	require.True(t, truncated)
	assert.Equal(t, 2, summary.TotalGroups)
	require.Len(t, summary.Groups, 1)
	assert.Contains(t, summary.Groups[0].Example, "retry")
}

func TestLogSummaryIgnoresFalseErrorFlags(t *testing.T) {
	t.Parallel()
	for _, probe := range []string{
		"msg=probe status=200 error=false",
		"msg=probe status=200 err=False",
		`{"msg":"probe","status":200,"error":false}`,
		`{"msg":"probe","status":200,"err":"false"}`,
	} {
		t.Run(probe, func(t *testing.T) {
			t.Parallel()
			lines := []string{"2026-04-18T12:00:01Z msg=response status=503"}
			for range 20 {
				lines = append(lines, "2026-04-18T12:00:02Z "+probe)
			}
			summary, truncated := summarizeLogs(parseServiceLogEntries(lines), false)
			require.False(t, truncated)
			require.Len(t, summary.Groups, 2)
			assert.Contains(t, summary.Groups[0].Example, "status=503")

			page, err := json.Marshal(map[string]any{"logs": lines, "count": len(lines)})
			require.NoError(t, err)
			compact := LogResultForHistory(string(page))
			assert.Contains(t, compact, "status=503")
			assert.NotContains(t, compact, "probe")
		})
	}
}

func TestSwarmHTTPLogSummary(t *testing.T) {
	t.Parallel()
	var lines []string
	for i := range 100 {
		status := 200
		if i == 5 {
			status = 503
		}
		fields := fmt.Sprintf(`"req_method":"GET","req_uri":"/api/v1/stacks","req_handler":"GET /api/v1/stacks",`+
			`"x-request-id":"request-%d","trace-id":"%032x"`, i, i+1)
		lines = append(lines,
			`{"level":"INFO","msg":"handling request",`+fields+`}`,
			fmt.Sprintf(`{"level":"INFO","msg":"request handled",%s,"req_status":%d,"latency":%d}`, fields, status, i),
		)
	}

	summary, truncated := summarizeLogs(parseServiceLogEntries(lines), false)
	require.False(t, truncated)
	require.Len(t, summary.Groups, 3)
	assert.Equal(t, 1, summary.Groups[0].Count)
	assert.Equal(t, 100, summary.Groups[1].Count)
	assert.Equal(t, 99, summary.Groups[2].Count)
	assert.Contains(t, summary.Groups[0].Example, "/api/v1/stacks")
	assertLogSignal(t, lines, summary, "req_status=503")
}

func TestSwarmDeploymentErrorSummary(t *testing.T) {
	t.Parallel()
	const cause = "state=failed exit_code=23: task: non-zero exit (23)"
	for _, tc := range []struct{ name, message string }{
		{"Go text", `2026/12/15 23:40:41 ERROR [gopipe] step failed err="` + strings.Repeat("wait: ", 100) + cause + `\ntask logs"`},
		{"JSON", `{"level":"ERROR","msg":"[gopipe] step failed","pipeline.run_id":"run-1",` +
			`"pipeline.step_name":"wait for service convergence","err":"` +
			strings.Repeat("服务: ", 100) + cause + `\nservice job task logs: unavailable"}`},
		{"logfmt", `level=error msg="sync failed" error="` + strings.Repeat("retry: ", 100) + cause + `"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lines := []string{tc.message, "2026/12/15 23:40:42 INFO ready"}
			summary, truncated := summarizeLogs(parseServiceLogEntries(lines), false)
			require.True(t, truncated)
			require.Len(t, summary.Groups, 2)
			assert.Equal(t, logparser.LevelError, summary.Groups[0].Level)
			assert.True(t, utf8.ValidString(summary.Groups[0].Example))
			if tc.name == "JSON" {
				assert.Contains(t, summary.Groups[0].Example, "wait for service convergence")
			}
			assertLogSignal(t, lines, summary, cause)
		})
	}
}

func assertLogSignal(t *testing.T, lines []string, summary *logSummary, signal string) {
	t.Helper()
	assert.Contains(t, summary.Groups[0].Example, signal)
	assert.LessOrEqual(t, len(summary.Groups[0].Example), maxLogExampleBytes)
	for _, page := range []map[string]any{
		{"summary": summary, "count": len(lines)},
		{"logs": lines, "count": len(lines)},
	} {
		data, err := json.Marshal(page)
		require.NoError(t, err)
		compact := LogResultForHistory(string(data))
		assert.LessOrEqual(t, len(compact), maxLogHistoryBytes)
		assert.Contains(t, compact, signal)
	}
}

func TestLogTraceBelongsToChosenExample(t *testing.T) {
	const span = "ABCDEF0123456789"
	var lines []string
	for i := 1; i <= 20; i++ {
		lines = append(lines, fmt.Sprintf(`2026-04-18T12:00:%02dZ {"level":"error","msg":"%s","status":500,"traceId":"%032X","X-Span-ID":"%s"}`, i, strings.Repeat("x", 500), i, span))
	}
	entries := parseServiceLogEntries(lines)
	summary, _ := summarizeLogs(entries, true)
	require.Len(t, summary.Groups, 1)
	group := summary.Groups[0]
	assert.Equal(t, 20, group.Count)
	assert.Equal(t, "00000000000000000000000000000014", group.TraceID)
	assert.Equal(t, strings.ToLower(span), group.SpanID)
	assert.NotContains(t, group.Example, span)
	assert.Equal(t, entries[0].Timestamp, group.FirstSeen)
	assert.Equal(t, entries[19].Timestamp, group.LastSeen)

	disabled, _ := summarizeLogs(entries, false)
	assert.Empty(t, disabled.Groups[0].TraceID)
	for _, id := range []any{nil, "00000000000000000000000000000000", "wrong", 42} {
		attrs := entries[19].Attributes
		delete(attrs, "traceId")
		if id != nil {
			attrs["trace.id"] = id
		}
		attrs["request_id"], attrs["correlation_id"] = group.TraceID, group.TraceID
		summary, _ = summarizeLogs(entries, true)
		require.Len(t, summary.Groups, 1)
		assert.Empty(t, summary.Groups[0].TraceID)
		assert.Empty(t, summary.Groups[0].SpanID)
		delete(attrs, "trace.id")
	}
}
