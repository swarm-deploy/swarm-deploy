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
	summary, truncated := summarizeLogs(entries)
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
			summary, truncated := summarizeLogs(entries)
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
	})
	require.Len(t, summary.Groups, 2)
	assert.True(t, truncated)
	assert.True(t, utf8.ValidString(summary.Groups[0].Example))
	assert.Contains(t, summary.Groups[0].Example, "[truncated]")
}

func TestLogSummaryEmptyWindow(t *testing.T) {
	t.Parallel()
	summary, truncated := summarizeLogs(nil)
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
	summary, truncated := summarizeLogs(entries)
	require.False(t, truncated)
	require.Len(t, summary.Groups, 2)
	assert.Equal(t, "2026-04-18T12:00:01Z", summary.Groups[0].LastSeen.Format(time.RFC3339))
	assert.Contains(t, summary.Groups[0].Example, "socket closed")
	assert.Contains(t, summary.Groups[1].Example, "retry")

	// An unencodable sample must not suppress the remaining groups.
	entries[0].Timestamp = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	summary, truncated = summarizeLogs(entries)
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
			summary, truncated := summarizeLogs(parseServiceLogEntries(lines))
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
