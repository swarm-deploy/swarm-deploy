package chat

import (
	"encoding/json/jsontext"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

func TestChatRunActivityRetainsMoreThanThirtyTwoCalls(t *testing.T) {
	run := newChatRun("request", "chat", domain.Turn{}, false, true)
	localizer := testAssistantTexts(t, "en")
	start := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	const count = 36
	for i := range count {
		call := domain.ToolCall{Name: "alert_list", Arguments: `{"limit":10}`, StartedAt: start}
		run.recordToolCall(i, call, false)
		if i+1 < count {
			call.FinishedAt = start.Add(1500 * time.Microsecond)
			run.recordToolCall(i, call, false)
		}
	}
	snapshot := run.snapshot(localizer)
	require.Len(t, snapshot.Activity, count)
	assert.Equal(t, "1", snapshot.Activity[0].ID)
	require.NotNil(t, snapshot.Activity[0].DurationMS)
	assert.EqualValues(t, 2, *snapshot.Activity[0].DurationMS)
	last := snapshot.Activity[count-1]
	assert.Equal(t, "36", last.ID)
	assert.Equal(t, domain.ActivityInProgress, last.Status)
	assert.Nil(t, last.DurationMS)

	snapshot.Activity[0].Arguments["limit"] = jsontext.Value("99")
	*snapshot.Activity[0].DurationMS = 99
	independent := run.snapshot(localizer)
	assert.Equal(t, "10", string(independent.Activity[0].Arguments["limit"]))
	assert.EqualValues(t, 2, *independent.Activity[0].DurationMS)
}
