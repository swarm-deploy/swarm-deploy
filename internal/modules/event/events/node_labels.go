package events

import "fmt"

// NodeLabelAction identifies the requested label operation.
type NodeLabelAction string

const (
	// NodeLabelActionSet adds or updates a label.
	NodeLabelActionSet NodeLabelAction = "set"
	// NodeLabelActionRemove removes a label.
	NodeLabelActionRemove NodeLabelAction = "remove"
)

// NodeLabelsChangeRequested records a validated request to change a node label.
type NodeLabelsChangeRequested struct {
	// NodeID identifies the requested Swarm node.
	NodeID string
	// Action identifies the requested operation.
	Action NodeLabelAction
	// Key is the label key.
	Key string
	// Value is present for set requests, including when set to an empty string.
	Value *string
	// Username is the authenticated user when available.
	Username string
}

// Type returns the event type.
func (*NodeLabelsChangeRequested) Type() Type { return TypeNodeLabelsChangeRequested }

// Message describes the requested operation.
func (e *NodeLabelsChangeRequested) Message() string {
	return fmt.Sprintf("Requested to %s label %q on node %s", e.Action, e.Key, e.NodeID)
}

// Details returns the requested label change and its actor.
func (e *NodeLabelsChangeRequested) Details() map[string]string {
	details := map[string]string{AttributeNodeID: e.NodeID, "action": string(e.Action), "key": e.Key}
	if e.Value != nil {
		details["value"] = *e.Value
	}
	if e.Username != "" {
		details[AttributeUsername] = e.Username
	}
	return details
}

// WithUsername returns a copy attributed to the authenticated user.
func (e *NodeLabelsChangeRequested) WithUsername(username string) Event {
	attributed := *e
	attributed.Username = username
	return &attributed
}
