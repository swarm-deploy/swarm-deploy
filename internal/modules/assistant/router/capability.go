package router

import (
	"slices"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
)

// Capability identifies a composable source of assistant context or tools.
type Capability string

const (
	// CapabilityServiceContext enables service.store RAG retrieval.
	CapabilityServiceContext Capability = "service_context"
	// CapabilityServiceRuntime enables read-only service runtime inspection.
	CapabilityServiceRuntime Capability = "service_runtime"
	// CapabilityServiceOperations enables mutating service operations.
	CapabilityServiceOperations Capability = "service_operations"
	// CapabilityCluster enables Swarm cluster inspection tools.
	CapabilityCluster Capability = "cluster"
	// CapabilityDockerEvents enables retrospective Docker Engine event queries across domains.
	CapabilityDockerEvents Capability = "docker_events"
	// CapabilityResourceProfiles enables Node Journal resource diagnostics.
	CapabilityResourceProfiles Capability = "resource_profiles"
	// CapabilityDeploymentHistory enables deployment, event, recommendation, and git history tools.
	CapabilityDeploymentHistory Capability = "deployment_history"
	// CapabilityAlertManagement enables read-only Alert Management inspection.
	CapabilityAlertManagement Capability = "alert_management"
	// CapabilityDeploymentSync enables manual deployment synchronization.
	CapabilityDeploymentSync Capability = "deployment_sync"
	// CapabilityPauseSync enables GitOps-owned Pause Sync inspection and confirmed mutations.
	CapabilityPauseSync Capability = "pause_sync"
	// CapabilityRegistry enables container registry image lookups.
	CapabilityRegistry Capability = "registry"
	// CapabilityExternalRelease enables upstream repository release lookups.
	CapabilityExternalRelease Capability = "external_release"
	// CapabilityDNS enables DNS resolution.
	CapabilityDNS Capability = "dns"
	// CapabilityTLS enables live TLS certificate diagnostics.
	CapabilityTLS Capability = "tls"
	// CapabilityMetrics enables application metrics lookup.
	CapabilityMetrics Capability = "metrics"
	// CapabilityPlatformDiagnostics enables read-only swarm-deploy control-plane diagnostics.
	CapabilityPlatformDiagnostics Capability = "platform_diagnostics"
	// CapabilityConfiguration enables read-only global configuration lookup.
	CapabilityConfiguration Capability = "configuration"
	// CapabilityArtifactHistory enables lookup of durable assistant-produced artifacts.
	CapabilityArtifactHistory Capability = "artifact_history"
	// CapabilityIncidentHistory enables saved postmortem generation and lookup.
	CapabilityIncidentHistory Capability = "incident_history"
)

var allCapabilities = []Capability{
	CapabilityServiceContext,
	CapabilityServiceRuntime,
	CapabilityServiceOperations,
	CapabilityCluster,
	CapabilityDockerEvents,
	CapabilityResourceProfiles,
	CapabilityDeploymentHistory,
	CapabilityAlertManagement,
	CapabilityDeploymentSync,
	CapabilityPauseSync,
	CapabilityRegistry,
	CapabilityExternalRelease,
	CapabilityDNS,
	CapabilityTLS,
	CapabilityMetrics,
	CapabilityPlatformDiagnostics,
	CapabilityConfiguration,
	CapabilityArtifactHistory,
	CapabilityIncidentHistory,
}

// CapabilityProfile describes the context and tools enabled by a capability.
type CapabilityProfile struct {
	// Tools contains the built-in tools enabled by the capability.
	Tools []string
	// ServiceContext reports whether the capability needs service RAG context.
	ServiceContext bool
}

var capabilityProfiles = map[Capability]CapabilityProfile{
	CapabilityConfiguration: {
		Tools: []string{string(config.AssistantToolNameSwarmDeployConfigGet)},
	},
	CapabilityServiceContext: {
		Tools:          []string{string(config.AssistantToolNameServiceList)},
		ServiceContext: true,
	},
	CapabilityServiceRuntime: {
		Tools: []string{
			"service_health_get",
			"service_logs_get",
			"service_task_list",
			"service_task_logs_get",
			"service_spec_get",
			"service_webroute_ping",
			"dependency_graph_get",
		},
	},
	CapabilityServiceOperations: {
		Tools: []string{
			"service_replicas_set",
			"service_restart_trigger",
			string(config.AssistantToolNameServiceSelfHealEnable),
			string(config.AssistantToolNameServiceSelfHealDisable),
			string(config.AssistantToolNameServiceImagePin),
		},
	},
	CapabilityPauseSync: {
		Tools: []string{"sync_pause_get", "sync_pause_set", "sync_pause_resume"},
	},
	CapabilityCluster: {
		Tools: []string{
			"swarm_node_list",
			"docker_network_list",
			"docker_plugin_list",
			"docker_secret_list",
		},
	},
	CapabilityResourceProfiles: {
		Tools: []string{
			string(config.AssistantToolNameGetServiceResourceProfile),
			string(config.AssistantToolNameGetContainerTimeline),
			string(config.AssistantToolNameGetNodeTopConsumers),
		},
	},
	CapabilityDockerEvents: {
		Tools: []string{string(config.AssistantToolNameDockerEventList), string(config.AssistantToolNameDockerEventGet)},
	},
	CapabilityDeploymentHistory: {
		Tools: []string{
			"history_event_list",
			"deployment_list",
			"deployment_get",
			"release_list",
			"release_get",
			"recommendation_list",
			"git_repository_diagnostics",
			"git_commit_list",
			"git_commit_diff",
		},
	},
	CapabilityAlertManagement: {
		Tools: []string{
			"alert_list",
			"alert_get",
		},
	},
	CapabilityDeploymentSync: {
		Tools: []string{
			"deploy_sync_trigger",
		},
	},
	CapabilityRegistry: {
		Tools: []string{
			"registry_image_version_get",
		},
	},
	CapabilityExternalRelease: {
		Tools: []string{
			"external_repository_release_latest_get",
		},
	},
	CapabilityDNS: {
		Tools: []string{
			"dns_name_resolve",
		},
	},
	CapabilityTLS: {
		Tools: []string{string(config.AssistantToolNameTLSCertificateCheck)},
	},
	CapabilityMetrics: {
		Tools: []string{
			"self_metrics_list",
		},
	},
	CapabilityPlatformDiagnostics: {
		Tools: []string{string(config.AssistantToolNameOutboxStatusGet)},
	},
	CapabilityArtifactHistory: {
		Tools: []string{string(config.AssistantToolNameArtifactSearch)},
	},
	CapabilityIncidentHistory: {
		Tools: []string{
			string(config.AssistantToolNamePostmortemSearch),
			string(config.AssistantToolNamePostmortemGet),
			string(config.AssistantToolNamePostmortemGenerate),
		},
	},
}

// Profile returns the tool and context profile for a capability.
func Profile(capability Capability) (CapabilityProfile, bool) {
	profile, ok := capabilityProfiles[capability]
	if !ok {
		return CapabilityProfile{}, false
	}
	profile.Tools = append([]string(nil), profile.Tools...)
	return profile, true
}

// DefaultCapabilities returns the legacy capability set for a route.
func DefaultCapabilities(route Route) []Capability {
	switch route {
	case RouteGeneral, RouteOutOfScope, RouteNeedsClarification, RoutePlatform:
		return nil
	case RouteServices:
		return []Capability{
			CapabilityServiceContext,
			CapabilityServiceRuntime,
			CapabilityResourceProfiles,
			CapabilityServiceOperations,
			CapabilityPauseSync,
			CapabilityRegistry,
			CapabilityExternalRelease,
		}
	case RouteCluster:
		return []Capability{CapabilityCluster, CapabilityAlertManagement, CapabilityResourceProfiles}
	case RouteDeployments:
		return []Capability{
			CapabilityDeploymentHistory, CapabilityAlertManagement, CapabilityDeploymentSync, CapabilityPauseSync,
		}
	case RouteDiagnostics:
		return []Capability{
			CapabilityServiceContext,
			CapabilityServiceRuntime,
			CapabilityDeploymentHistory,
			CapabilityAlertManagement,
			CapabilityCluster,
			CapabilityDockerEvents,
			CapabilityResourceProfiles,
			CapabilityRegistry,
			CapabilityExternalRelease,
			CapabilityDNS,
			CapabilityTLS,
			CapabilityMetrics,
			CapabilityPlatformDiagnostics,
		}
	case RouteLookups:
		return []Capability{
			CapabilityRegistry,
			CapabilityExternalRelease,
			CapabilityDNS,
			CapabilityTLS,
			CapabilityMetrics,
		}
	default:
		return nil
	}
}

// NormalizeCapabilities validates capabilities and removes duplicates while preserving order.
func NormalizeCapabilities(capabilities []Capability) ([]Capability, bool) {
	if len(capabilities) == 0 {
		return nil, true
	}
	result := make([]Capability, 0, len(capabilities))
	seen := make(map[Capability]struct{}, len(capabilities))
	for _, capability := range capabilities {
		if !slices.Contains(allCapabilities, capability) {
			return nil, false
		}
		if _, ok := seen[capability]; ok {
			continue
		}
		seen[capability] = struct{}{}
		result = append(result, capability)
	}
	return result, true
}

// HasCapability reports whether the capability list contains target.
func HasCapability(capabilities []Capability, target Capability) bool {
	for _, capability := range capabilities {
		if capability == target {
			return true
		}
	}
	return false
}

// ReadOnlyCapabilities returns all capabilities that expose read-only tools for dynamic expansion.
func ReadOnlyCapabilities() []Capability {
	result := make([]Capability, 0, len(allCapabilities))
	for _, capability := range allCapabilities {
		if IsReadOnlyCapability(capability) {
			result = append(result, capability)
		}
	}
	return result
}

// IsReadOnlyCapability reports whether a capability can be enabled dynamically without write operations.
func IsReadOnlyCapability(capability Capability) bool {
	if !slices.Contains(allCapabilities, capability) {
		return false
	}
	return capability != CapabilityServiceOperations && capability != CapabilityDeploymentSync
}

// ReadOnlyCapabilityForTool returns the read-only capability that exposes a tool.
func ReadOnlyCapabilityForTool(toolName string) (Capability, bool) {
	for _, capability := range allCapabilities {
		if !IsReadOnlyCapability(capability) {
			continue
		}
		profile, ok := capabilityProfiles[capability]
		if ok && slices.Contains(profile.Tools, toolName) {
			return capability, true
		}
	}
	return "", false
}
