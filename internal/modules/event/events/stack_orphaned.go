package events

// StackOrphaned records a change to the accepted stack list, independent of Swarm state.
type StackOrphaned struct {
	// StackName is the previously configured name.
	StackName string
	// Revision is the accepted Git commit where the absence was detected.
	Revision string
	// RequestID identifies the review opened for this removal, when available.
	RequestID string
	// URL opens the read-only review when a public origin is configured.
	URL string
}

func (e *StackOrphaned) Type() Type { return TypeStackOrphaned }

func (e *StackOrphaned) Message() string {
	msg := "Stack " + e.StackName + " was removed from GitOps at " + e.Revision + ". Swarm resources were kept."
	if e.URL != "" {
		msg += " " + e.URL
	}
	return msg
}

func (e *StackOrphaned) Details() map[string]string {
	details := map[string]string{AttributeStackName: e.StackName, "revision": e.Revision}
	if e.RequestID != "" {
		details["request_id"] = e.RequestID
	}
	if e.URL != "" {
		details["url"] = e.URL
	}
	return details
}
