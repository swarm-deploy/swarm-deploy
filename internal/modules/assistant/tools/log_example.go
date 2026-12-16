package tools

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
)

var logStatusFields = []string{"req_status", "status", "status_code", "http.status_code"}

// Keep short lines verbatim. Give status and error details priority over
// request metadata in both the summary and the smaller history preview.
func formatLogExample(entry logparser.Entry) (string, bool) {
	raw := entry.RawMessage
	if len(raw) <= maxLogPreviewBytes || len(entry.Attributes) == 0 {
		return truncateLogExample(raw, maxLogExampleBytes)
	}

	var parts []string
	addFields := func(names ...string) {
		for _, name := range names {
			if value := entry.Attributes[name]; value != nil {
				parts = append(parts, fmt.Sprint(name, "=", value))
			}
		}
	}
	addFields(logStatusFields...)
	addFields("exit_code")
	if entry.Message != "" && entry.Message != raw {
		parts = append(parts, entry.Message)
	}
	addFields("pipeline.step_name", "req_method", "req_uri", "req_handler")
	addFields("stack", "service", "stack.name", "service.name", "cause", "err", "error")
	if len(parts) == 0 || len(parts) == 1 && parts[0] == entry.Message {
		return truncateLogExample(raw, maxLogExampleBytes)
	}
	return truncateLogExample(strings.Join(parts, " "), maxLogExampleBytes)
}

// Swarm errors include the operation at the start and the cause at the end
// of the first line. Task logs can follow as literal or escaped newlines.
func truncateLogExample(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	if !strings.Contains(text, "err=") && !strings.Contains(text, "error=") &&
		!strings.Contains(text, "cause=") && !strings.Contains(text, "exit_code=") {
		return truncateTaskLogText(text, limit)
	}
	line, _, _ := strings.Cut(text, "\n")
	line, _, _ = strings.Cut(line, `\n`)
	if len(line) <= maxLogPreviewBytes {
		return truncateTaskLogText(text, limit)
	}

	// Keep the cause in the first preview even if the full example is longer.
	const tailBytes = 64
	start := len(line) - tailBytes
	// Avoid starting the excerpt in the middle of a task ID or word.
	if space := strings.IndexByte(line[start:], ' '); space >= 0 && space < tailBytes/2 {
		start += space + 1
	}
	if exit := strings.Index(line, "exit_code="); exit >= tailBytes && exit < start {
		start = exit
	}
	for !utf8.RuneStart(line[start]) {
		start++
	}
	tail, _ := truncateTaskLogText(line[start:], tailBytes)
	head, _ := truncateTaskLogText(line, min(start, maxLogPreviewBytes-len(tail)-1))
	return head + " " + tail, true
}
