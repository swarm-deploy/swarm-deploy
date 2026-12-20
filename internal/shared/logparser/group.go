package logparser

import (
	jsonv1 "encoding/json"
	"regexp"
	"slices"
	"strconv"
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

func variableAttribute(name string) bool {
	switch strings.ToLower(name) {
	case "latency", "pipeline.run_id",
		"request_id", "requestid", "request.id", "request-id", "x-request-id", "x_request_id",
		"correlation_id", "correlationid", "correlation.id", "correlation-id", "x-correlation-id", "x_correlation_id",
		"trace_id", "traceid", "trace.id", "trace-id", "x-trace-id", "x_trace_id",
		"span_id", "spanid", "span.id", "span-id", "x-span-id", "x_span_id",
		"duration", "duration_ms", "durationms", "duration.ms", "duration-ms",
		"elapsed", "elapsed_ms", "elapsedms", "elapsed.ms", "elapsed-ms":
		return true
	}
	return false
}

func attributeKey(attributes map[string]any) (string, bool) {
	var names []string
	for name := range attributes {
		if !variableAttribute(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	const initialCapacity = 64
	key := make([]byte, 0, initialCapacity)
	for _, name := range names {
		key = strconv.AppendQuote(key, name)
		key = appendAttributeValue(key, attributes[name], 1)
		if key == nil {
			return "", false
		}
	}
	return string(key), true
}

// Encode the types produced by Parser directly into the grouping key.
// A nil result asks entryKey to fall back to the original log line.
func appendAttributeValue(key []byte, value any, depth int) []byte {
	// Match the JSON nesting limit and bound recursion for manually constructed entries.
	const maxDepth = 10000
	if depth > maxDepth {
		return nil
	}

	switch v := value.(type) {
	case string:
		return strconv.AppendQuote(key, v)
	case jsonv1.Number:
		return append(key, v.String()...)
	case bool:
		return strconv.AppendBool(key, v)
	case nil:
		return append(key, "null"...)
	case map[string]any:
		// Nested objects retain all fields, regardless of key order.
		var names []string
		for name := range v {
			names = append(names, name)
		}
		slices.Sort(names)

		key = append(key, '{')
		for _, name := range names {
			key = strconv.AppendQuote(key, name)
			key = appendAttributeValue(key, v[name], depth+1)
			if key == nil {
				return nil
			}
		}
		return append(key, '}')
	case []any:
		key = append(key, '[')
		for i, item := range v {
			if i > 0 {
				key = append(key, ',')
			}
			key = appendAttributeValue(key, item, depth+1)
			if key == nil {
				return nil
			}
		}
		return append(key, ']')
	default:
		return nil
	}
}

func entryKey(entry Entry) groupKey {
	key := groupKey{level: entry.Level, stream: entry.Stream, message: entry.Message}
	if len(entry.Attributes) > 0 {
		attributes, ok := attributeKey(entry.Attributes)
		if !ok {
			return groupKey{level: entry.Level, stream: entry.Stream, message: entry.RawMessage}
		}
		key.attributes = attributes

		// A structured record without a message field uses its raw body as Message.
		if entry.Message == entry.RawMessage {
			key.message = ""
		}
	}
	key.message = variableText.ReplaceAllString(key.message, "<*>")
	return key
}
