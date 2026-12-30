package events

import (
	"fmt"
	"time"
)

// SyncPauseEvent is the safe durable contract shared by pause lifecycle events.
type SyncPauseEvent struct {
	// Scope is either stack or service.
	Scope string
	// StackName identifies the GitOps stack.
	StackName string
	// ServiceName is set only for service scope.
	ServiceName string
	// ExpiresAt is nil for a pause without expiration and for explicit resume.
	ExpiresAt *time.Time
}

func (e SyncPauseEvent) details(username string) map[string]string {
	details := map[string]string{AttributeStackName: e.StackName, "scope": e.Scope}
	if e.ServiceName != "" {
		details[AttributeServiceName] = e.ServiceName
	}
	if e.ExpiresAt != nil {
		details["expires_at"] = e.ExpiresAt.UTC().Format(time.RFC3339Nano)
	}
	if username != "" {
		details[AttributeUsername] = username
	}
	return details
}

func (e SyncPauseEvent) target() string {
	if e.ServiceName != "" {
		return e.StackName + "/" + e.ServiceName
	}
	return e.StackName
}

// SyncPaused reports creation or expiration change of a direct pause.
type SyncPaused struct {
	SyncPauseEvent
	// Username identifies the user who created or updated the pause, when available.
	Username string
}

// Type returns the durable event type.
func (*SyncPaused) Type() Type { return TypeSyncPaused }

// Message returns a safe summary.
func (e *SyncPaused) Message() string { return fmt.Sprintf("Sync paused for %s", e.target()) }

// Details returns target and expiration metadata.
func (e *SyncPaused) Details() map[string]string { return e.details(e.Username) }

// WithUsername returns a copy attributed to the initiating user.
func (e *SyncPaused) WithUsername(username string) Event {
	return &SyncPaused{SyncPauseEvent: e.SyncPauseEvent, Username: username}
}

// SyncResumed reports explicit removal of a direct pause.
type SyncResumed struct {
	SyncPauseEvent
	// Username identifies the user who removed the pause, when available.
	Username string
}

// Type returns the durable event type.
func (*SyncResumed) Type() Type { return TypeSyncResumed }

// Message returns a safe summary.
func (e *SyncResumed) Message() string { return fmt.Sprintf("Sync resumed for %s", e.target()) }

// Details returns target metadata.
func (e *SyncResumed) Details() map[string]string { return e.details(e.Username) }

// WithUsername returns a copy attributed to the initiating user.
func (e *SyncResumed) WithUsername(username string) Event {
	return &SyncResumed{SyncPauseEvent: e.SyncPauseEvent, Username: username}
}

// SyncPauseExpired reports natural expiration removed during an ordinary sync.
type SyncPauseExpired struct{ SyncPauseEvent }

// Type returns the durable event type.
func (*SyncPauseExpired) Type() Type { return TypeSyncPauseExpired }

// Message returns a safe summary.
func (e *SyncPauseExpired) Message() string {
	return fmt.Sprintf("Sync pause expired for %s", e.target())
}

// Details returns target and original expiration metadata.
func (e *SyncPauseExpired) Details() map[string]string { return e.details("") }
