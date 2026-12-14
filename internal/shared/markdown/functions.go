package markdown

import "strings"

// Code wraps an identifier in a Markdown code span.
func Code(value string) string {
	value = strings.TrimSpace(value)
	fence := "`"
	for strings.Contains(value, fence) {
		fence += "`"
	}
	return fence + value + fence
}
