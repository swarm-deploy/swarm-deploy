package logparser

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/swarm-deploy/swarm-deploy/internal/shared/utils"
)

// Level is a normalized structured log severity.
type Level string

const (
	// LevelTrace contains highly detailed diagnostic entries.
	LevelTrace Level = "TRACE"
	// LevelDebug contains developer-oriented diagnostic entries.
	LevelDebug Level = "DEBUG"
	// LevelInfo contains informational entries and plain-text fallbacks.
	LevelInfo Level = "INFO"
	// LevelWarn contains warning entries.
	LevelWarn Level = "WARN"
	// LevelError contains error entries.
	LevelError Level = "ERROR"
	// LevelFatal contains fatal or panic entries.
	LevelFatal Level = "FATAL"
)

var levels = []Level{LevelTrace, LevelDebug, LevelInfo, LevelWarn, LevelError, LevelFatal}

const (
	unixMillisecondsThreshold = 1e12
	severityCaptureIndex      = 1
	plainTextTimestampPattern = `\d{4}(?:-\d{2}-\d{2}|/\d{2}/\d{2})(?:T|\s)\d{2}:\d{2}:\d{2}` +
		`(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?`
	plainTextLevelPattern = `TRACE|DEBUG|INFO|WARN|WARNING|ERROR|FATAL|CRITICAL`
)

var (
	timestampKeys = []string{"timestamp", "time", "ts", "@timestamp", "@t"}
	levelKeys     = []string{"level", "severity", "severity_text", "log.level", "@l"}
	messageKeys   = []string{"message", "msg", "event", "@m"}

	plainTextLevelPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^` + plainTextTimestampPattern + `\s+(` + plainTextLevelPattern + `)\b`),
		regexp.MustCompile(
			`(?i)^` + plainTextTimestampPattern + `\s+-\s+[^\r\n]+?\s+-\s+(` +
				plainTextLevelPattern + `)\s+-\s+`,
		),
		regexp.MustCompile(`(?i)^(TRACE|DEBUG|INFO|WARN|WARNING|ERROR|FATAL|CRITICAL):[A-Za-z0-9_.-]+:`),
		regexp.MustCompile(`(?i)^\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2} \[(DEBUG|INFO|NOTICE|WARN|ERROR|CRIT|ALERT|EMERG)\]`),
	}
)

// Entry is a normalized task log entry.
type Entry struct {
	// Timestamp is the application timestamp when available, otherwise the Docker timestamp.
	Timestamp time.Time `json:"timestamp,omitempty"`
	// Stream preserves the Docker stdout or stderr stream metadata.
	Stream string `json:"stream"`
	// Level is the normalized severity.
	Level Level `json:"level,omitempty"`
	// Message is the normalized human-readable message.
	Message string `json:"message"`
	// Attributes contains structured fields not used for normalization.
	Attributes map[string]any `json:"attributes,omitempty"`
	// RawMessage is the original application log line without the Docker timestamp.
	RawMessage string `json:"raw_message,omitempty"`
}

// RawEntry is one Docker task log entry before optional application-log parsing.
type RawEntry struct {
	// Timestamp is the Docker-provided log timestamp.
	Timestamp time.Time
	// Stream is stdout or stderr.
	Stream string
	// Message is the application log line without the Docker timestamp.
	Message string
}

// Parser normalizes JSON, logfmt, and plain-text log lines.
type Parser struct{}

// NewParser creates a structured task log parser.
func NewParser() *Parser {
	return &Parser{}
}

// Levels returns normalized levels in display order.
func Levels() []Level {
	return append([]Level(nil), levels...)
}

// ParseLevel converts a user-provided severity into a normalized level.
func ParseLevel(value string) (Level, bool) {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "TRACE", "TRC", "VERBOSE":
		return LevelTrace, true
	case "DEBUG", "DBG":
		return LevelDebug, true
	case "INFO", "INFORMATION", "NOTICE":
		return LevelInfo, true
	case "WARN", "WARNING":
		return LevelWarn, true
	case "ERROR", "ERR":
		return LevelError, true
	case "FATAL", "CRITICAL", "CRIT", "PANIC", "DPANIC", "EMERGENCY", "EMERG", "ALERT":
		return LevelFatal, true
	default:
		return "", false
	}
}

// Parse normalizes one raw application log line.
func (p *Parser) Parse(raw RawEntry) Entry {
	entry := Entry{
		Timestamp:  raw.Timestamp.UTC(),
		Stream:     raw.Stream,
		Level:      LevelInfo,
		Message:    raw.Message,
		RawMessage: raw.Message,
	}

	if fields, ok := parseJSONFields(raw.Message); ok {
		return normalizeFields(entry, fields)
	}
	if fields, ok := parseLogfmtFields(raw.Message); ok {
		return normalizeFields(entry, fields)
	}
	if level, ok := parsePlainTextLevel(raw.Message); ok {
		entry.Level = level
	}

	return entry
}

func parsePlainTextLevel(raw string) (Level, bool) {
	for _, pattern := range plainTextLevelPatterns {
		matches := pattern.FindStringSubmatch(raw)
		if len(matches) > severityCaptureIndex {
			return ParseLevel(matches[severityCaptureIndex])
		}
	}

	return "", false
}

func parseJSONFields(raw string) (map[string]any, bool) {
	var fields map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &fields, utils.PreserveJSONNumbers(),
		jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true),
	); err != nil {
		return nil, false
	}

	return fields, len(fields) > 0
}

func parseLogfmtFields(raw string) (map[string]any, bool) {
	input := strings.TrimSpace(raw)
	fields := map[string]any{}

	for len(input) > 0 {
		input = strings.TrimLeftFunc(input, unicode.IsSpace)
		if input == "" {
			break
		}

		equals := strings.IndexByte(input, '=')
		if equals <= 0 {
			return nil, false
		}
		key := input[:equals]
		if !validLogfmtKey(key) {
			return nil, false
		}
		input = input[equals+1:]

		value, rest, ok := readLogfmtValue(input)
		if !ok {
			return nil, false
		}
		fields[key] = value
		input = rest
	}

	return fields, len(fields) > 0
}

func validLogfmtKey(key string) bool {
	if key == "" {
		return false
	}
	for _, character := range key {
		if unicode.IsSpace(character) || character == '"' || character == '=' {
			return false
		}
	}

	return true
}

func readLogfmtValue(input string) (string, string, bool) {
	if input == "" {
		return "", "", true
	}
	if input[0] != '"' {
		end := strings.IndexFunc(input, unicode.IsSpace)
		if end < 0 {
			return input, "", true
		}

		return input[:end], input[end:], true
	}

	escaped := false
	for index := 1; index < len(input); index++ {
		switch {
		case escaped:
			escaped = false
		case input[index] == '\\':
			escaped = true
		case input[index] == '"':
			value, err := strconv.Unquote(input[:index+1])
			if err != nil {
				return "", "", false
			}
			rest := input[index+1:]
			if rest != "" && !unicode.IsSpace(rune(rest[0])) {
				return "", "", false
			}

			return value, rest, true
		}
	}

	return "", "", false
}

func normalizeFields(entry Entry, fields map[string]any) Entry {
	attributes := cloneFields(fields)

	if timestampValue, path, ok := findField(fields, timestampKeys); ok {
		deleteField(attributes, path)
		// Keep Docker time when the application timestamp cannot be encoded as RFC3339.
		const maxRFC3339Year = 9999
		timestamp, parsed := parseTimestamp(timestampValue)
		if parsed && timestamp.Year() >= 0 && timestamp.Year() <= maxRFC3339Year {
			entry.Timestamp = timestamp
		}
	}
	if levelValue, path, ok := findField(fields, levelKeys); ok {
		deleteField(attributes, path)
		if level, parsed := parseStructuredLevel(levelValue); parsed {
			entry.Level = level
		}
	}
	if messageValue, path, ok := findField(fields, messageKeys); ok {
		deleteField(attributes, path)
		entry.Message = stringValue(messageValue)
	}

	if len(attributes) > 0 {
		entry.Attributes = attributes
	}

	return entry
}

func parseStructuredLevel(value any) (Level, bool) {
	if number, ok := value.(jsonv1.Number); ok {
		switch number.String() {
		case "10":
			return LevelTrace, true
		case "20":
			return LevelDebug, true
		case "30":
			return LevelInfo, true
		case "40":
			return LevelWarn, true
		case "50":
			return LevelError, true
		case "60":
			return LevelFatal, true
		}
	}

	return ParseLevel(stringValue(value))
}

func findField(fields map[string]any, candidates []string) (any, []string, bool) {
	for _, candidate := range candidates {
		if value, key, ok := findMapField(fields, candidate); ok {
			return value, []string{key}, true
		}
		if !strings.Contains(candidate, ".") {
			continue
		}
		if value, path, ok := findNestedField(fields, strings.Split(candidate, ".")); ok {
			return value, path, true
		}
	}

	return nil, nil, false
}

func findNestedField(fields map[string]any, candidates []string) (any, []string, bool) {
	current := fields
	path := make([]string, 0, len(candidates))

	for index, candidate := range candidates {
		value, key, ok := findMapField(current, candidate)
		if !ok {
			return nil, nil, false
		}
		path = append(path, key)
		if index == len(candidates)-1 {
			return value, path, true
		}

		current, ok = value.(map[string]any)
		if !ok {
			return nil, nil, false
		}
	}

	return nil, nil, false
}

func findMapField(fields map[string]any, candidate string) (any, string, bool) {
	for key, value := range fields {
		if strings.EqualFold(key, candidate) {
			return value, key, true
		}
	}

	return nil, "", false
}

func deleteField(fields map[string]any, path []string) {
	if len(path) == 0 {
		return
	}
	if len(path) == 1 {
		delete(fields, path[0])

		return
	}

	nested, ok := fields[path[0]].(map[string]any)
	if !ok {
		return
	}
	deleteField(nested, path[1:])
	if len(nested) == 0 {
		delete(fields, path[0])
	}
}

func cloneFields(fields map[string]any) map[string]any {
	cloned := make(map[string]any, len(fields))
	for key, value := range fields {
		cloned[key] = value
	}

	return cloned
}

func parseTimestamp(value any) (time.Time, bool) {
	switch typed := value.(type) {
	case string:
		layouts := []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006-01-02 15:04:05.999999999Z07:00",
			"2006-01-02 15:04:05",
		}
		for _, layout := range layouts {
			parsed, err := time.Parse(layout, typed)
			if err == nil {
				return parsed.UTC(), true
			}
		}
	case jsonv1.Number:
		value, err := typed.Float64()
		if err == nil {
			seconds, nanoseconds := splitUnixTimestamp(value)
			return time.Unix(seconds, nanoseconds).UTC(), true
		}
	case float64:
		seconds, nanoseconds := splitUnixTimestamp(typed)
		return time.Unix(seconds, nanoseconds).UTC(), true
	}

	return time.Time{}, false
}

func splitUnixTimestamp(value float64) (int64, int64) {
	if value > unixMillisecondsThreshold {
		value /= 1000
	}
	seconds := int64(value)
	nanoseconds := int64((value - float64(seconds)) * float64(time.Second))

	return seconds, nanoseconds
}

func stringValue(value any) string {
	if text, ok := value.(string); ok {
		return text
	}

	encoded, err := json.Marshal(value, jsonv1.DefaultOptionsV1())
	if err != nil {
		return ""
	}

	return string(encoded)
}
