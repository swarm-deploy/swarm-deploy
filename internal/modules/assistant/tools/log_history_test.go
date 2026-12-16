package tools

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogResultForHistory(t *testing.T) {
	t.Parallel()
	const small = `{"count":1,"logs":["ready"]}`
	assert.Equal(t, small, LogResultForHistory(small))
	noise := strings.Repeat("routine ", 200)
	for _, test := range []struct {
		name, input string
	}{
		{
			"raw service",
			`{"logs":["2026-12-10T06:52:01Z ERROR refused","2026-12-10T06:52:02Z ` + noise + `"]}`,
		},
		{
			"raw task",
			`{"entries":[{"message":"ERROR refused"},{"message":"` + noise + `"}]}`,
		},
		{
			"parsed task",
			`{"entries":[{"level":"ERROR","message":"refused","raw_message":"level=error msg=refused"},` +
				`{"level":"INFO","raw_message":"` + noise + `"}]}`,
		},
		{
			"summary",
			`{"summary":{"total_groups":2,"groups":[{"level":"ERROR","example":"refused","count":1},` +
				`{"level":"INFO","example":"` + noise + `","count":1}]}}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := LogResultForHistory(test.input)
			assert.LessOrEqual(t, len(result), maxLogHistoryBytes)
			assert.NotContains(t, result, "routine")
			assert.NotContains(t, result, `"entries"`)
			assert.NotContains(t, result, `"logs"`)
			var page struct {
				Compacted bool       `json:"compacted"`
				Summary   logSummary `json:"summary"`
			}
			require.NoError(t, json.Unmarshal([]byte(result), &page))
			assert.True(t, page.Compacted)
			assert.Equal(t, 2, page.Summary.TotalGroups)
			require.Len(t, page.Summary.Groups, 1)
			assert.Contains(t, page.Summary.Groups[0].Example, "refused")
			assert.Equal(t, result, LogResultForHistory(result))
		})
	}
}

func TestLogResultForHistoryBoundsEscapedContent(t *testing.T) {
	t.Parallel()
	const cursor = "2026-12-10T06:52:00Z"
	for _, sample := range []string{strings.Repeat("界", 300), strings.Repeat("\x00", 300)} {
		data, err := json.Marshal(map[string]any{"count": 1, "truncated": true, "next_until": cursor, "logs": []string{sample}})
		require.NoError(t, err)
		result := LogResultForHistory(string(data))
		assert.LessOrEqual(t, len(result), maxLogHistoryBytes)
		assert.Contains(t, result, cursor)
		assert.Contains(t, result, `"truncated":true`)
		assert.Contains(t, result, `"count":1`)
	}
	assert.JSONEq(t, `{"compacted":true,"truncated":true}`, LogResultForHistory(strings.Repeat("x", maxLogHistoryBytes+1)))
}
