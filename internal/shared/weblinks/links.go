// Package weblinks builds links to routes in the swarm-deploy UI.
package weblinks

import (
	"net/url"
	"strings"
)

// Route is a UI path and query independent of where the application is mounted.
type Route struct {
	path  string
	query string
}

// Overview opens the overview page.
func Overview() Route {
	return Route{path: "/overview"}
}

// NewAssistantChat opens a new assistant chat from the overview.
func NewAssistantChat() Route {
	return Overview().withQuery(url.Values{"assistant": {"new"}})
}

// Realtime opens the live service overview.
func Realtime() Route {
	return Route{path: "/realtime"}
}

// CronHistory opens the run history drawer for the service on Realtime.
func CronHistory(stack, service string) Route {
	query := url.Values{"cronHistory": {"1"}, "service": {service}}
	if stack != "" {
		query.Set("stack", stack)
	}
	return Realtime().withQuery(query)
}

// Events opens the events and alerts page.
func Events() Route {
	return Route{path: "/events"}
}

// Alert opens the alert details on the events and alerts page.
func Alert(id string) Route {
	return Events().withQuery(url.Values{"tab": {"alerts"}, "alert_id": {id}})
}

// Deployment opens the deployment details on the deployments page.
func Deployment(id string) Route {
	return Route{path: "/deployments"}.withQuery(url.Values{"deployment_id": {id}})
}

func (r Route) withQuery(query url.Values) Route {
	r.query = query.Encode()
	return r
}

// Path returns the path and query under basePath. An empty basePath gives the
// application-relative path for a client that adds the mount prefix itself.
func (r Route) Path(basePath string) string {
	target := url.URL{Path: strings.TrimSuffix(basePath, "/") + r.path, RawQuery: r.query}
	return target.String()
}

// PublicURL returns the absolute URL using the configured HTTP(S) origin,
// or an empty string when the origin is unset.
func (r Route) PublicURL(origin, basePath string) string {
	if origin == "" {
		return ""
	}
	return strings.TrimSuffix(origin, "/") + r.Path(basePath)
}

// ManifestRelative returns the URL relative to the PWA manifest.
func (r Route) ManifestRelative() string {
	return "." + r.Path("")
}
