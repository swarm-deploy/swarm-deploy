package assistant

import (
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/router"
)

var assistantUtilityTools = []string{
	"date",
}

var assistantSecurityTools = []string{
	assistantPromptInjectionReportTool,
}

// RouteProfile describes route-specific response guidance.
// Context and tools are selected independently through capabilities.
type RouteProfile struct {
	// Prompt is route-specific guidance appended to the base system prompt.
	Prompt string
}

//nolint:exhaustive // Terminal routes do not have a response profile.
var routeProfiles = map[router.Route]RouteProfile{
	router.RouteGeneral: {
		Prompt: platformPrompt,
	},
	router.RoutePlatform: {
		Prompt: platformPrompt,
	},
	router.RouteServices: {
		Prompt: servicesPrompt,
	},
	router.RouteCluster: {
		Prompt: clusterPrompt,
	},
	router.RouteDeployments: {
		Prompt: deploymentsPrompt,
	},
	router.RouteDiagnostics: {
		Prompt: diagnosticsPrompt,
	},
	router.RouteLookups: {
		Prompt: lookupsPrompt,
	},
}

func routeProfile(route router.Route) (RouteProfile, bool) {
	profile, ok := routeProfiles[route]
	if !ok {
		return RouteProfile{}, false
	}

	profile.Prompt = strings.TrimSpace(profile.Prompt)
	return profile, true
}
