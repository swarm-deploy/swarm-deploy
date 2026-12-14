package actions

import (
	"embed"
	"fmt"
	"net/url"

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
type Builder struct {
	origin    string
	basePath  string
	localizer *sharedlanguage.Localizer
}

// NewBuilder creates an action builder. An empty origin disables actions.
func NewBuilder(origin, basePath, language string) (Builder, error) {
	localizer, err := sharedlanguage.New(language, catalogs, "messages.en.json", "messages.ru.json")
	if err != nil {
		return Builder{}, fmt.Errorf("load notification action texts: %w", err)
	}
	if _, parseErr := url.Parse(origin); parseErr != nil {
		return Builder{}, fmt.Errorf("parse notification origin: %w", parseErr)
	}
	return Builder{origin: origin, basePath: basePath, localizer: localizer}, nil
}

// Deployment returns the action that opens a deployment in the web interface.
func (b Builder) Deployment(deploymentID string) []Action {
	if b.origin == "" || deploymentID == "" {
		return nil
	}
	return []Action{{
		Text: b.localizer.Text("action.deployment"), URL: weblinks.Deployment(deploymentID).PublicURL(b.origin, b.basePath),
	}}
}

// Alert returns the action that opens an alert in the web interface.
func (b Builder) Alert(alertID string) []Action {
	if b.origin == "" || alertID == "" {
		return nil
	}
	return []Action{{
		Text: b.localizer.Text("action.alert"), URL: weblinks.Alert(alertID).PublicURL(b.origin, b.basePath),
	}}
}
