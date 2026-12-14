package actions

import (
	"embed"
	"fmt"

	sharedlanguage "github.com/swarm-deploy/swarm-deploy/internal/shared/language"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
)

//go:embed messages.en.json messages.ru.json
var catalogs embed.FS

// Action is a transport-neutral notification link.
type Action struct {
	// Text is the localized action label.
	Text string `json:"text"`
	// URL is the absolute action destination.
	URL string `json:"url"`
}

// Builder creates transport-neutral actions for notification payloads.
type Builder interface {
	// Deployment returns the action that opens a deployment in the web interface.
	Deployment(deploymentID string) []Action
	// Alert returns the action that opens an alert in the web interface.
	Alert(alertID string) []Action
}

type builder struct {
	router    weblinks.Router
	localizer *sharedlanguage.Localizer
}

// NewBuilder creates an action builder using the supplied UI router.
func NewBuilder(router weblinks.Router, language string) (Builder, error) {
	localizer, err := sharedlanguage.New(language, catalogs, "messages.en.json", "messages.ru.json")
	if err != nil {
		return nil, fmt.Errorf("load notification action texts: %w", err)
	}
	return builder{router: router, localizer: localizer}, nil
}

// Deployment returns the action that opens a deployment in the web interface.
func (b builder) Deployment(deploymentID string) []Action {
	if deploymentID == "" {
		return nil
	}
	return []Action{{
		Text: b.localizer.Text("action.deployment"), URL: b.router.Deployment(deploymentID),
	}}
}

// Alert returns the action that opens an alert in the web interface.
func (b builder) Alert(alertID string) []Action {
	if alertID == "" {
		return nil
	}
	return []Action{{
		Text: b.localizer.Text("action.alert"), URL: b.router.Alert(alertID),
	}}
}

// NoopBuilder omits notification actions when no public UI origin is configured.
type NoopBuilder struct{}

// Deployment returns no actions.
func (NoopBuilder) Deployment(string) []Action {
	return nil
}

// Alert returns no actions.
func (NoopBuilder) Alert(string) []Action {
	return nil
}
