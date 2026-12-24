package domain

import "encoding/json/jsontext"

// ActivityStatus describes one tool invocation, independently of the chat request status.
type ActivityStatus string

const (
	// ActivityInProgress means the tool is running.
	ActivityInProgress ActivityStatus = "in_progress"
	// ActivityCompleted means the tool returned successfully.
	ActivityCompleted ActivityStatus = "completed"
	// ActivityFailed means the tool returned an error.
	ActivityFailed ActivityStatus = "failed"
	// ActivityCancelled means the invocation was interrupted by cancellation.
	ActivityCancelled ActivityStatus = "cancelled"
)

// Activity contains client-visible metadata for one tool invocation.
type Activity struct {
	// ID is the stable invocation ordinal within the reply.
	ID string `json:"id"`
	// Tool is the technical tool name.
	Tool string `json:"tool"`
	// Title is the localized tool name.
	Title string `json:"title"`
	// Arguments preserves the JSON values passed to the tool.
	Arguments map[string]jsontext.Value `json:"arguments"`
	// Status describes the invocation outcome.
	Status ActivityStatus `json:"status"`
	// DurationMS is rounded elapsed time when both timestamps are known.
	DurationMS *int64 `json:"duration_ms,omitempty"`
}
