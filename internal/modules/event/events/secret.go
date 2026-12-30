package events

import "fmt"

// SecretCreated records a standalone Docker secret created through the API.
type SecretCreated struct {
	// SecretID is the identifier returned by Docker.
	SecretID string
	// SecretName is the name of the created secret.
	SecretName string
	// Username is the authenticated user when available.
	Username string
}

// Type returns the event type.
func (*SecretCreated) Type() Type { return TypeSecretCreated }

// Message describes the created secret.
func (e *SecretCreated) Message() string {
	return fmt.Sprintf("Secret %s created", e.SecretName)
}

// Details returns the secret identity and its creator.
func (e *SecretCreated) Details() map[string]string {
	details := map[string]string{AttributeSecretID: e.SecretID, AttributeSecretName: e.SecretName}
	if e.Username != "" {
		details[AttributeUsername] = e.Username
	}
	return details
}

// WithUsername returns a copy attributed to the authenticated user.
func (e *SecretCreated) WithUsername(username string) Event {
	attributed := *e
	attributed.Username = username
	return &attributed
}
