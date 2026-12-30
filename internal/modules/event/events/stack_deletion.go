package events

// StackDeletion carries only safe, durable transition metadata.
type StackDeletion struct {
	// Kind identifies the transition in the envelope.
	Kind Type `json:"-"`
	// RequestID identifies one removal decision.
	RequestID string `json:"request_id"`
	// StackName is the GitOps target.
	StackName string `json:"stack"`
	// Revision is the accepted revision where absence was detected.
	Revision string `json:"revision"`
	// Username is the user making the decision when known.
	Username string `json:"username,omitempty"`
	// Reason is an application-defined safe result.
	Reason string `json:"reason,omitempty"`
	// URL opens a read-only review.
	URL string `json:"url,omitempty"`
}

func (e *StackDeletion) Type() Type { return e.Kind }
func (e *StackDeletion) Message() string {
	msg := e.Kind.String() + " · " + e.StackName
	if e.Reason != "" {
		msg += " · " + e.Reason
	}
	if e.URL != "" {
		msg += " " + e.URL
	}
	return msg
}
func (e *StackDeletion) Details() map[string]string {
	details := map[string]string{
		AttributeStackName: e.StackName,
		"request_id":       e.RequestID,
		"revision":         e.Revision,
		"reason":           e.Reason,
		"url":              e.URL,
	}
	if e.Username != "" {
		details[AttributeUsername] = e.Username
	}
	return details
}
