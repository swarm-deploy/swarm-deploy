package events

// StackOrphaned records a change to the accepted stack list, independent of Swarm state.
type StackOrphaned struct {
	// StackName is the previously configured name.
	StackName string
	// Revision is the accepted Git commit where the absence was detected.
	Revision string
}

func (e *StackOrphaned) Type() Type { return TypeStackOrphaned }

func (e *StackOrphaned) Message() string {
	return "Stack " + e.StackName + " was removed from GitOps at " + e.Revision + ". Swarm resources were kept."
}

func (e *StackOrphaned) Details() map[string]string {
	return map[string]string{AttributeStackName: e.StackName, "revision": e.Revision}
}
