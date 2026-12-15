package tools

import (
	"encoding/json/v2"

	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/utils"
)

const maxLogHistoryBytes = 512

// LogResultForHistory keeps one priority group after the model has seen the
// complete page. The matching tool call already supplies the target and window.
func LogResultForHistory(content string) string {
	if len(content) <= maxLogHistoryBytes {
		return content
	}

	const omitted = `{"compacted":true,"truncated":true}`
	var page struct {
		// Compacted distinguishes a history excerpt from a fresh read.
		Compacted bool `json:"compacted"`
		// Count is the original number of selected lines.
		Count int `json:"count"`
		// Truncated indicates missing data in the original result.
		Truncated bool `json:"truncated"`
		// NextUntil allows paging through older service logs.
		NextUntil string `json:"next_until,omitempty"`
		// Summary contains the priority group and the original group count.
		Summary *logSummary `json:"summary"`
		// Logs is populated only when decoding a raw service page.
		Logs []string `json:"logs,omitempty"`
		// Entries is populated only when decoding a raw task page.
		Entries []logparser.Entry `json:"entries,omitempty"`
	}
	if err := json.Unmarshal([]byte(content), &page, utils.PreserveJSONNumbers()); err != nil {
		return omitted
	}
	if page.Summary == nil {
		entries := page.Entries
		if len(page.Logs) > 0 {
			entries = parseServiceLogEntries(page.Logs)
		} else {
			parseRawTaskEntries(entries)
		}
		page.Summary, _ = summarizeLogs(entries)
	}
	page.Compacted = true
	page.Logs, page.Entries = nil, nil
	if len(page.Summary.Groups) > 0 {
		page.Summary.Groups = page.Summary.Groups[:1]
		group := &page.Summary.Groups[0]
		const previewBytes = 160
		group.Example, _ = truncateTaskLogText(group.Example, previewBytes)
	}
	encoded, err := json.Marshal(page)
	// Escaping control characters can expand even a short preview.
	if len(encoded) > maxLogHistoryBytes && len(page.Summary.Groups) > 0 {
		page.Summary.Groups[0].Example = "[omitted]"
		encoded, err = json.Marshal(page)
	}
	if err != nil || len(encoded) > maxLogHistoryBytes {
		return omitted
	}
	return string(encoded)
}

func parseRawTaskEntries(entries []logparser.Entry) {
	parser := logparser.NewParser()
	for i, entry := range entries {
		if entry.Level == "" {
			entries[i] = parser.Parse(logparser.RawEntry{
				Timestamp: entry.Timestamp, Stream: entry.Stream, Message: entry.Message,
			})
		}
	}
}
