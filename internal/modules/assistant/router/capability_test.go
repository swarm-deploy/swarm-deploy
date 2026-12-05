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

	tlsProfile, ok := Profile(CapabilityTLS)
	require.True(t, ok)
	assert.Equal(t, []string{string(config.AssistantToolNameTLSCertificateCheck)}, tlsProfile.Tools)

	incidentProfile, ok := Profile(CapabilityIncidentHistory)
	require.True(t, ok)
	assert.ElementsMatch(t, []string{
		string(config.AssistantToolNamePostmortemSearch),
		string(config.AssistantToolNamePostmortemGet),
		string(config.AssistantToolNamePostmortemGenerate),
	}, incidentProfile.Tools)

	artifactProfile, ok := Profile(CapabilityArtifactHistory)
	require.True(t, ok)
	assert.Equal(t, []string{string(config.AssistantToolNameArtifactSearch)}, artifactProfile.Tools)

	operationsProfile, ok := Profile(CapabilityServiceOperations)
	require.True(t, ok)
	assert.ElementsMatch(t, []string{
		string(config.AssistantToolNameServiceReplicasSet),
		string(config.AssistantToolNameServiceRestartTrigger),
		string(config.AssistantToolNameServiceSelfHealEnable),
		string(config.AssistantToolNameServiceSelfHealDisable),
		string(config.AssistantToolNameServiceImagePin),
	}, operationsProfile.Tools)
}
