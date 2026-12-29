package tools

import (
	"cmp"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
)

const (
	logModeRaw            = "raw"
	logModeSummary        = "summary"
	maxLogSummaryBytes    = 4 << 10
	maxLogExampleBytes    = 384
	maxLogPreviewBytes    = 160
	maxRawServiceLogBytes = 16 << 10
)

func logModeSchema() map[string]any {
	return map[string]any{
		"type":    "string",
		"enum":    []string{logModeSummary, logModeRaw},
		"default": logModeSummary,
		"description": "Summary groups similar lines with counts and one recent example. " +
			"Use raw with a narrow time range for exact lines, order or stack traces.",
	}
}

func validateLogMode(mode string) error {
	if mode != "" && mode != logModeRaw && mode != logModeSummary {
		return fmt.Errorf("mode must be %s or %s", logModeSummary, logModeRaw)
	}
	return nil
}

type logSummary struct {
	// TotalGroups includes groups omitted to fit the response.
	TotalGroups int `json:"total_groups"`
	// Groups contains the highest-priority examples from this window.
	Groups []logExample `json:"groups"`
}

type logExample struct {
	// Level is the normalized log severity.
	Level logparser.Level `json:"level"`
	// Stream identifies stdout or stderr when available.
	Stream string `json:"stream,omitempty"`
	// Count is the number of lines represented by this group.
	Count int `json:"count"`
	// FirstSeen is the earliest observation in this group.
	FirstSeen time.Time `json:"first_seen"`
	// LastSeen is the observation represented by Example.
	LastSeen time.Time `json:"last_seen"`
	// TraceID identifies only the selected example.
	TraceID string `json:"trace_id,omitempty"`
	// SpanID identifies the corresponding span when present.
	SpanID string `json:"span_id,omitempty"`
	// Example contains a recent log line or its diagnostic fields.
	Example string `json:"example"`
}

func summarizeLogs(entries []logparser.Entry, linkTraces bool) (*logSummary, bool) {
	groups := logparser.GroupEntries(entries)
	slices.SortStableFunc(groups, compareLogGroups)
	summary := &logSummary{TotalGroups: len(groups), Groups: []logExample{}}
	header, _ := json.Marshal(summary, jsonv1.DefaultOptionsV1())
	remaining := maxLogSummaryBytes - len(header)
	truncated := false
	for _, group := range groups {
		entry := group.Example
		var traceID, spanID string
		if linkTraces {
			traceID, spanID = entry.TraceIDs()
		}
		sample, shortened := formatLogExample(entry)
		example := logExample{
			TraceID: traceID, SpanID: spanID, Level: entry.Level, Stream: entry.Stream, Count: group.Count,
			FirstSeen: group.FirstSeen, LastSeen: entry.Timestamp, Example: sample,
		}
		encoded, err := json.Marshal(example, jsonv1.DefaultOptionsV1())
		if err != nil {
			truncated = true
			continue
		}
		if len(encoded)+1 > remaining {
			truncated = true
			break
		}
		truncated = truncated || shortened
		remaining -= len(encoded) + 1 // Include the comma between groups.
		summary.Groups = append(summary.Groups, example)
	}
	return summary, truncated
}

func compareLogGroups(a, b logparser.Group) int {
	return cmp.Or(
		cmp.Compare(logPriority(b.Example), logPriority(a.Example)),
		cmp.Compare(b.Count, a.Count),
		b.Example.Timestamp.Compare(a.Example.Timestamp),
	)
}

func logPriority(entry logparser.Entry) int {
	const (
		normal = iota
		warning
		failure
		fatal
	)
	// Plain text can fall back to INFO. Use leading severity markers only
	// for ranking so the original level and task filter semantics stay intact.
	level := entry.Level
	if level == logparser.LevelInfo && entry.Message == entry.RawMessage {
		prefix, _, _ := strings.Cut(entry.Message, " ")
		if parsed, ok := logparser.ParseLevel(strings.Trim(prefix, "[]:")); ok {
			level = parsed
		}
	}
	if level == logparser.LevelFatal {
		return fatal
	}
	if level == logparser.LevelError || hasLogFailureFields(entry.Attributes) {
		return failure
	}
	if level == logparser.LevelWarn {
		return warning
	}
	return normal
}

func hasLogFailureFields(fields map[string]any) bool {
	for _, key := range []string{"error", "err"} {
		value := fields[key]
		if text, ok := value.(string); ok && strings.EqualFold(strings.TrimSpace(text), "false") {
			continue
		}
		if value != nil && value != "" && value != false {
			return true
		}
	}
	for _, key := range logStatusFields {
		var status string
		switch value := fields[key].(type) {
		case jsonv1.Number:
			status = value.String()
		case string:
			status = value
		default:
			continue
		}
		const maxServerError = 599
		code, err := strconv.Atoi(status)
		if err == nil && code >= http.StatusInternalServerError && code <= maxServerError {
			return true
		}
	}
	return false
}

// Keep a contiguous suffix so the oldest returned Docker timestamp remains the page cursor.
func rawServiceLogPage(lines []string) ([]string, bool) {
	remaining := maxRawServiceLogBytes - 1 // Allow for array delimiters and the final comma counted below.
	for i := len(lines) - 1; i >= 0; i-- {
		encoded, err := json.Marshal(lines[i], jsonv1.DefaultOptionsV1())
		if err != nil || len(encoded)+1 > remaining {
			if i == len(lines)-1 {
				// JSON control characters may expand to six bytes each.
				const maxEscapedBytes = 6
				line, _ := truncateTaskLogText(lines[i], maxRawServiceLogBytes/maxEscapedBytes)
				return []string{line}, true
			}
			return lines[i+1:], true
		}
		remaining -= len(encoded) + 1
	}
	return lines, false
}
