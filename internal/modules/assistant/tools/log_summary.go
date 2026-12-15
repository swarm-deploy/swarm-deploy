package tools

import (
	"cmp"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
)

const (
	logModeRaw            = "raw"
	logModeSummary        = "summary"
	maxLogSummaryBytes    = 4 << 10
	maxLogExampleBytes    = 384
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
	// Example is one bounded original message, not a reconstruction.
	Example string `json:"example"`
}

func summarizeLogs(entries []logparser.Entry) (*logSummary, bool) {
	groups := logparser.GroupEntries(entries)
	slices.SortStableFunc(groups, compareLogGroups)
	summary := &logSummary{TotalGroups: len(groups), Groups: []logExample{}}
	header, _ := json.Marshal(summary, jsonv1.DefaultOptionsV1())
	remaining := maxLogSummaryBytes - len(header)
	truncated := false
	for _, group := range groups {
		entry := group.Example
		sample, shortened := truncateTaskLogText(entry.RawMessage, maxLogExampleBytes)
		example := logExample{
			Level: entry.Level, Stream: entry.Stream, Count: group.Count,
			FirstSeen: group.FirstSeen, LastSeen: entry.Timestamp, Example: sample,
		}
		encoded, err := json.Marshal(example, jsonv1.DefaultOptionsV1())
		if err != nil || len(encoded)+1 > remaining {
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
	if entry.Level == logparser.LevelFatal || strings.HasPrefix(entry.Message, "panic:") {
		return fatal
	}
	if entry.Level == logparser.LevelError {
		return failure
	}
	if entry.Level == logparser.LevelWarn {
		return warning
	}
	return normal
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
