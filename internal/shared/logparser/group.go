package logparser

import (
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"regexp"
	"strings"
	"time"
)

// Group describes matching entries within a single log window.
type Group struct {
	// Example is the most recent original entry, including its timestamp.
	Example Entry
	// FirstSeen is the earliest timestamp in the group.
	FirstSeen time.Time
	// Count is the number of matching entries.
	Count int
}

type groupKey struct {
	level      Level
	stream     string
	message    string
	attributes string
}

// GroupEntries groups normalized logs in first occurrence order, without changing the source entries.
func GroupEntries(entries []Entry) []Group {
	indices := make(map[groupKey]int)
	groups := make([]Group, 0)
	for _, entry := range entries {
		key := entryKey(entry)
		index, found := indices[key]
		if !found {
			indices[key] = len(groups)
			groups = append(groups, Group{Example: entry, FirstSeen: entry.Timestamp, Count: 1})
			continue
		}

		group := &groups[index]
		group.Count++
		if entry.Timestamp.Before(group.FirstSeen) {
			group.FirstSeen = entry.Timestamp
		}
		if !entry.Timestamp.Before(group.Example.Timestamp) {
			group.Example = entry
		}
	}
	return groups
}

// Keep status codes, ports and error text. Only normalize recognizable variable values.
var variableText = regexp.MustCompile(
	`(?i)^` + plainTextTimestampPattern + `\s+|\b[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}\b|` +
		`\b(?:\d{1,3}\.){3}\d{1,3}\b|_-?\d{10,}\b`,
)

func entryKey(entry Entry) groupKey {
	key := groupKey{level: entry.Level, stream: entry.Stream, message: entry.Message}
	if len(entry.Attributes) > 0 {
		fields := cloneFields(entry.Attributes)
		for name := range fields {
			switch strings.ToLower(name) {
			case "request_id", "requestid", "trace_id", "traceid", "trace.id", "span_id", "spanid", "span.id",
				"duration", "duration_ms", "elapsed", "elapsed_ms":
				delete(fields, name)
			}
		}

		if len(fields) > 0 {
			// Sort map keys recursively so field order never determines group membership.
			encoded, err := json.Marshal(fields, jsonv1.DefaultOptionsV1())
			if err != nil {
				return groupKey{level: entry.Level, stream: entry.Stream, message: entry.RawMessage}
			}
			key.attributes = string(encoded)
		}
		// A structured record without a message field uses its raw body as Message.
		if entry.Message == entry.RawMessage {
			key.message = ""
		}
	}
	key.message = variableText.ReplaceAllString(key.message, "<*>")
	return key
}
