// Package weblinks builds links to routes in the swarm-deploy UI.
package weblinks

import (
	"net/url"
	"strings"
)

// Router builds UI links using a configured origin and base path.
type Router struct {
	origin   string
	basePath string
}

// NewRouter creates a router. An empty origin produces relative links.
func NewRouter(origin, basePath string) Router {
	return Router{
		origin:   strings.TrimSuffix(origin, "/"),
		basePath: strings.TrimSuffix(basePath, "/"),
	}
}

// Overview opens the overview page.
func (r Router) Overview() string {
	return r.link("/overview", nil)
}

// NewAssistantChat opens a new assistant chat from the overview.
func (r Router) NewAssistantChat() string {
	return r.AssistantChat("new")
}

// AssistantChat opens a saved conversation.
func (r Router) AssistantChat(id string) string {
	return r.link("/overview", url.Values{"assistant": {id}})
}

// AssistantArtifact opens an artifact in its source chat.
func (r Router) AssistantArtifact(chatID, artifactID string) string {
	return r.link("/overview", url.Values{"assistant": {chatID}, "artifact": {artifactID}})
}

// Resolve expands application paths saved before a public origin was configured.
func (r Router) Resolve(path string) string {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return path
	}
	if path == r.basePath || strings.HasPrefix(path, r.basePath+"/") {
		return r.origin + path
	}
	return r.origin + r.basePath + path
}

// Realtime opens the live service overview.
func (r Router) Realtime() string {
	return r.link("/realtime", nil)
}

// CronHistory opens the run history drawer for the service on Realtime.
func (r Router) CronHistory(stack, service, runID string) string {
	query := url.Values{"cronHistory": {"1"}, "service": {service}}
	if runID != "" {
		query.Set("cronRun", runID)
	}
	if stack != "" {
		query.Set("stack", stack)
	}
	return r.link("/realtime", query)
}

// Events opens the events and alerts page.
func (r Router) Events() string {
	return r.link("/events", nil)
}

// Alert opens the alert details on the events and alerts page.
func (r Router) Alert(id string) string {
	return r.link("/events", url.Values{"tab": {"alerts"}, "alert_id": {id}})
}

// StackDeletion opens a read-only review of the request on the stack page.
func (r Router) StackDeletion(stack, id string) string {
	return r.link("/stacks/"+stack, url.Values{"deletion": {id}})
}

// Deployment opens the deployment details on the deployments page.
func (r Router) Deployment(id string) string {
	return r.link("/deployments", url.Values{"deployment_id": {id}})
}

func (r Router) link(path string, query url.Values) string {
	target := url.URL{Path: r.basePath + path, RawQuery: query.Encode()}
	return r.origin + target.String()
}
