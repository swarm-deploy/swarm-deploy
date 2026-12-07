package router

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
)

func TestOperationalToolCapabilities(t *testing.T) {
	serviceContextProfile, ok := Profile(CapabilityServiceContext)
	require.True(t, ok)
	assert.Equal(t, []string{string(config.AssistantToolNameServiceList)}, serviceContextProfile.Tools)
	assert.True(t, serviceContextProfile.ServiceContext)

	serviceRuntimeProfile, ok := Profile(CapabilityServiceRuntime)
	require.True(t, ok)
	assert.Contains(t, serviceRuntimeProfile.Tools, "service_task_list")
	assert.Contains(t, serviceRuntimeProfile.Tools, "service_health_get")

	deploymentProfile, ok := Profile(CapabilityDeploymentHistory)
	require.True(t, ok)
	assert.Contains(t, deploymentProfile.Tools, "git_repository_diagnostics")
	assert.Contains(t, deploymentProfile.Tools, "deployment_list")
	assert.Contains(t, deploymentProfile.Tools, "deployment_get")
	assert.Contains(t, deploymentProfile.Tools, "release_list")
	assert.Contains(t, deploymentProfile.Tools, "release_get")
	assert.Contains(t, deploymentProfile.Tools, "history_event_list")

	alertProfile, ok := Profile(CapabilityAlertManagement)
	require.True(t, ok)
	assert.ElementsMatch(t, []string{"alert_list", "alert_get"}, alertProfile.Tools)

	platformDiagnosticsProfile, ok := Profile(CapabilityPlatformDiagnostics)
	require.True(t, ok)
	assert.Equal(t, []string{string(config.AssistantToolNameOutboxStatusGet)}, platformDiagnosticsProfile.Tools)

	testCases := []struct {
		name         string
		route        Route
		capabilities []Capability
	}{
		{name: "deployments", route: RouteDeployments,
			capabilities: []Capability{CapabilityDeploymentHistory, CapabilityAlertManagement}},
		{name: "diagnostics", route: RouteDiagnostics,
			capabilities: []Capability{
				CapabilityDeploymentHistory, CapabilityAlertManagement, CapabilityPlatformDiagnostics,
			}},
		{name: "cluster", route: RouteCluster,
			capabilities: []Capability{CapabilityAlertManagement}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			actual := DefaultCapabilities(testCase.route)
			for _, capability := range testCase.capabilities {
				assert.Contains(t, actual, capability)
			}
		})
	}
}

func TestDeploymentReleaseLookupUsesServiceContext(t *testing.T) {
	serviceProfile, ok := Profile(CapabilityServiceContext)
	require.True(t, ok)
	assert.True(t, serviceProfile.ServiceContext)
	assert.Contains(t, serviceProfile.Tools, string(config.AssistantToolNameServiceList))

	deploymentProfile, ok := Profile(CapabilityDeploymentHistory)
	require.True(t, ok)
	assert.NotContains(t, deploymentProfile.Tools, string(config.AssistantToolNameServiceList))
	assert.Contains(t, deploymentProfile.Tools, "release_list")

	assert.Contains(t, routerSystemPrompt,
		`"Покажи release сервиса api" -> deployments; service_context + deployment_history`)
}

func TestTLSCapability(t *testing.T) {
	profile, ok := Profile(CapabilityTLS)
	require.True(t, ok)
	assert.Equal(t, []string{string(config.AssistantToolNameTLSCertificateCheck)}, profile.Tools)
}

func TestServiceDeploymentFailureCanComposeOperationalCapabilities(t *testing.T) {
	capabilities, ok := NormalizeCapabilities([]Capability{
		CapabilityServiceContext,
		CapabilityServiceRuntime,
		CapabilityDeploymentHistory,
		CapabilityAlertManagement,
	})
	require.True(t, ok)
	assert.True(t, HasCapability(capabilities, CapabilityDeploymentHistory))
	assert.True(t, HasCapability(capabilities, CapabilityAlertManagement))
	assert.Contains(t, routerSystemPrompt, "Почему упал деплой infra-monitoring?")
}

func TestRouterPromptRoutesServiceLinksToServiceContext(t *testing.T) {
	assert.Contains(t, routerSystemPrompt,
		`"Дай ссылку на графану" -> services; service_context`)
	assert.Contains(t, routerSystemPrompt, "Returning a configured service link is services, not lookups")
}

func TestRouterUsesDeploymentHistoryForReleases(t *testing.T) {
	assert.Contains(t, routerSystemPrompt,
		`"Что раскатилось в deployment-42?" -> deployments; deployment_history`)
	assert.NotContains(t, routerSystemPrompt, "route: releases")
}

func TestRouterUsesServiceRuntimeForServiceSpec(t *testing.T) {
	assert.Contains(t, routerSystemPrompt,
		`"Service spec prod/api" -> services; service_context + service_runtime`)
}

func TestIncidentHistoryCapabilityUsesExistingDiagnosticsRoute(t *testing.T) {
	profile, ok := Profile(CapabilityIncidentHistory)
	require.True(t, ok)
	assert.ElementsMatch(t, []string{
		string(config.AssistantToolNamePostmortemSearch),
		string(config.AssistantToolNamePostmortemGet),
		string(config.AssistantToolNamePostmortemGenerate),
	}, profile.Tools)
	assert.NotContains(t, DefaultCapabilities(RouteDiagnostics), CapabilityIncidentHistory,
		"incident history must only be selected when comparison with saved incidents is useful")
	assert.Contains(t, routerSystemPrompt,
		`"Составь postmortem" -> diagnostics; incident_history`)
	assert.Contains(t, routerSystemPrompt,
		`"Покажи прошлые инциденты с prod/api" -> diagnostics; incident_history`)
	assert.NotContains(t, routerSystemPrompt, "route: postmortem")
}

func TestArtifactHistoryCapabilityUsesExistingPlatformRoute(t *testing.T) {
	profile, ok := Profile(CapabilityArtifactHistory)
	require.True(t, ok)
	assert.Equal(t, []string{string(config.AssistantToolNameArtifactSearch)}, profile.Tools)
	assert.NotContains(t, DefaultCapabilities(RoutePlatform), CapabilityArtifactHistory,
		"artifact history must only be selected for explicit prior-work lookup")
	assert.Contains(t, routerSystemPrompt,
		`"Найди PR, который ассистент создавал для Pause Sync" -> platform; artifact_history`)
	assert.Contains(t, routerSystemPrompt,
		`"Покажи ветку из прошлого чата про self-heal" -> platform; artifact_history`)
}

func TestReadOnlyCapabilitiesExcludeMutatingCapabilities(t *testing.T) {
	readOnly := ReadOnlyCapabilities()
	assert.NotEmpty(t, readOnly)
	assert.NotContains(t, readOnly, CapabilityServiceOperations)
	assert.NotContains(t, readOnly, CapabilityDeploymentSync)
	assert.Contains(t, readOnly, CapabilityPauseSync)
	assert.Contains(t, readOnly, CapabilityTLS)
	assert.Contains(t, readOnly, CapabilityConfiguration)
	assert.Contains(t, readOnly, CapabilityIncidentHistory)

	assert.False(t, IsReadOnlyCapability(CapabilityServiceOperations))
	assert.False(t, IsReadOnlyCapability(CapabilityDeploymentSync))
	assert.False(t, IsReadOnlyCapability(Capability("unknown")))
	assert.True(t, IsReadOnlyCapability(CapabilityServiceRuntime))
	assert.True(t, IsReadOnlyCapability(CapabilityPauseSync))
}

func TestReadOnlyCapabilityForTool(t *testing.T) {
	testCases := []struct {
		name       string
		tool       string
		capability Capability
		found      bool
	}{
		{name: "service spec", tool: "service_spec_get", capability: CapabilityServiceRuntime, found: true},
		{name: "configuration", tool: string(config.AssistantToolNameSwarmDeployConfigGet),
			capability: CapabilityConfiguration, found: true},
		{name: "writable service operation", tool: "service_restart_trigger"},
		{name: "unknown tool", tool: "unknown"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			capability, found := ReadOnlyCapabilityForTool(testCase.tool)
			assert.Equal(t, testCase.found, found)
			assert.Equal(t, testCase.capability, capability)
		})
	}
}

func TestRouterSystemPromptRemainsCompact(t *testing.T) {
	assert.Less(t, len(routerSystemPrompt), 8000,
		"router prompt should remain compact to keep cold routing token usage low")
}

func TestDockerEventsCapability(t *testing.T) {
	profile, ok := Profile(CapabilityDockerEvents)
	require.True(t, ok)
	assert.Equal(t, []string{"docker_event_list", "docker_event_get"}, profile.Tools)
	assert.Contains(t, allCapabilities, CapabilityDockerEvents)
	assert.Contains(t, ReadOnlyCapabilities(), CapabilityDockerEvents)
	assert.Contains(t, DefaultCapabilities(RouteDiagnostics), CapabilityDockerEvents)
	assert.NotContains(t, DefaultCapabilities(RouteCluster), CapabilityDockerEvents)
	assert.Contains(t, routerSystemPrompt, "service_context + docker_events")
	assert.Contains(t, routerSystemPrompt, "cluster + docker_events")
}
