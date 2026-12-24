package chat

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strconv"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
)

// activityCall keeps only the metadata needed to project a tool invocation.
type activityCall struct {
	name       string
	arguments  string
	status     domain.ActivityStatus
	startedAt  time.Time
	finishedAt time.Time
}

func newActivityCall(call domain.ToolCall) activityCall {
	status := domain.ActivityCompleted
	if call.Error != "" {
		status = domain.ActivityFailed
	}
	return activityCall{
		name: call.Name, arguments: call.Arguments, status: status,
		startedAt: call.StartedAt, finishedAt: call.FinishedAt,
	}
}

func activityCalls(calls []domain.ToolCall) []activityCall {
	result := make([]activityCall, len(calls))
	for i, call := range calls {
		result[i] = newActivityCall(call)
	}
	return result
}

// projectActivity creates a fresh snapshot from live or persisted invocation metadata.
// Assign ordinal IDs before hiding successful loader calls.
func projectActivity(localizer *texts.Localizer, calls []activityCall) []domain.Activity {
	result := make([]domain.Activity, 0, len(calls))
	for i, call := range calls {
		if call.name == engine.ToolLoadToolName && call.status == domain.ActivityCompleted {
			continue
		}
		var arguments map[string]jsontext.Value
		if err := json.Unmarshal([]byte(call.arguments), &arguments); err != nil || arguments == nil {
			arguments = make(map[string]jsontext.Value)
		}
		item := domain.Activity{
			ID: strconv.Itoa(i + 1), Tool: call.name, Title: localizer.TextOr("tool."+call.name, call.name),
			Arguments: arguments, Status: call.status,
		}
		if call.status != domain.ActivityInProgress && !call.startedAt.IsZero() &&
			!call.finishedAt.IsZero() && !call.finishedAt.Before(call.startedAt) {
			item.DurationMS = new(call.finishedAt.Sub(call.startedAt).Round(time.Millisecond).Milliseconds())
		}
		result = append(result, item)
	}
	return result
}
