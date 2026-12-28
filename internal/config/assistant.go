package config

import (
	"strings"

	"github.com/artarts36/specw"
)

// AssistantToolName identifies a built-in assistant tool.
type AssistantToolName string

const (
	AssistantToolNameTraceGet           AssistantToolName = "trace_get"
	AssistantToolNameTraceSearch        AssistantToolName = "trace_search"
	AssistantToolNameTraceServiceList   AssistantToolName = "trace_service_list"
	AssistantToolNameTraceOperationList AssistantToolName = "trace_operation_list"

	AssistantToolNameCronJobList  AssistantToolName = "cron_job_list"
	AssistantToolNameCronRunList  AssistantToolName = "cron_run_list"
	AssistantToolNameCronRunGet   AssistantToolName = "cron_run_get"
	AssistantToolNameCronJobStart AssistantToolName = "cron_job_start"

	AssistantToolNameHistoryEventList                   AssistantToolName = "history_event_list"
	AssistantToolNameAlertList                          AssistantToolName = "alert_list"
	AssistantToolNameAlertGet                           AssistantToolName = "alert_get"
	AssistantToolNameDeploymentList                     AssistantToolName = "deployment_list"
	AssistantToolNameDeployTimelineGet                  AssistantToolName = "deploy_timeline_get"
	AssistantToolNameDeploymentGet                      AssistantToolName = "deployment_get"
	AssistantToolNameReleaseList                        AssistantToolName = "release_list"
	AssistantToolNameReleaseGet                         AssistantToolName = "release_get"
	AssistantToolNameDeploySyncTrigger                  AssistantToolName = "deploy_sync_trigger"
	AssistantToolNameSyncPauseGet                       AssistantToolName = "sync_pause_get"
	AssistantToolNameSyncPauseSet                       AssistantToolName = "sync_pause_set"
	AssistantToolNameSyncPauseResume                    AssistantToolName = "sync_pause_resume"
	AssistantToolNameSwarmNodeList                      AssistantToolName = "swarm_node_list"
	AssistantToolNameDockerEventList                    AssistantToolName = "docker_event_list"
	AssistantToolNameGetServiceResourceProfile          AssistantToolName = "get_service_resource_profile"
	AssistantToolNameGetContainerTimeline               AssistantToolName = "get_container_timeline"
	AssistantToolNameClusterStorageOverviewGet          AssistantToolName = "cluster_storage_overview_get"
	AssistantToolNameClusterNodeStorageGet              AssistantToolName = "cluster_node_storage_get"
	AssistantToolNameClusterVolumeProfileGet            AssistantToolName = "cluster_volume_profile_get"
	AssistantToolNameClusterUnusedVolumeList            AssistantToolName = "cluster_unused_volume_list"
	AssistantToolNameGetNodeTopConsumers                AssistantToolName = "get_node_top_consumers"
	AssistantToolNameDockerEventGet                     AssistantToolName = "docker_event_get"
	AssistantToolNameDockerNetworkList                  AssistantToolName = "docker_network_list"
	AssistantToolNameDockerPluginList                   AssistantToolName = "docker_plugin_list"
	AssistantToolNameDockerSecretList                   AssistantToolName = "docker_secret_list"
	AssistantToolNameServiceList                        AssistantToolName = "service_list"
	AssistantToolNameServiceLogsGet                     AssistantToolName = "service_logs_get"
	AssistantToolNameServiceTaskList                    AssistantToolName = "service_task_list"
	AssistantToolNameServiceTaskLogsGet                 AssistantToolName = "service_task_logs_get"
	AssistantToolNameServiceSpecGet                     AssistantToolName = "service_spec_get"
	AssistantToolNameServiceHealthGet                   AssistantToolName = "service_health_get"
	AssistantToolNameDNSNameResolve                     AssistantToolName = "dns_name_resolve"
	AssistantToolNameTLSCertificateCheck                AssistantToolName = "tls_certificate_check"
	AssistantToolNameServiceWebRoutePing                AssistantToolName = "service_webroute_ping"
	AssistantToolNameDependencyGraphGet                 AssistantToolName = "dependency_graph_get"
	AssistantToolNameRecommendationList                 AssistantToolName = "recommendation_list"
	AssistantToolNameServiceReplicasSet                 AssistantToolName = "service_replicas_set"
	AssistantToolNameServiceRestartTrigger              AssistantToolName = "service_restart_trigger"
	AssistantToolNameServiceSelfHealEnable              AssistantToolName = "service_self_heal_enable"
	AssistantToolNameServiceSelfHealDisable             AssistantToolName = "service_self_heal_disable"
	AssistantToolNameServiceImagePin                    AssistantToolName = "service_image_pin"
	AssistantToolNameRegistryImageVersionGet            AssistantToolName = "registry_image_version_get"
	AssistantToolNameGitRepositoryDiagnostics           AssistantToolName = "git_repository_diagnostics"
	AssistantToolNameGitCommitList                      AssistantToolName = "git_commit_list"
	AssistantToolNameGitCommitDiff                      AssistantToolName = "git_commit_diff"
	AssistantToolNameExternalRepositoryReleaseLatestGet AssistantToolName = "external_repository_release_latest_get"
	AssistantToolNameDate                               AssistantToolName = "date"
	AssistantToolNameSelfMetricsList                    AssistantToolName = "self_metrics_list"
	AssistantToolNameOutboxStatusGet                    AssistantToolName = "outbox_status_get"
	AssistantToolNameAssistantPromptInjectionReport     AssistantToolName = "assistant_prompt_injection_report"
	AssistantToolNameSwarmDeployConfigGet               AssistantToolName = "swarm_deploy_config_get"
	AssistantToolNameArtifactSearch                     AssistantToolName = "artifact_search"
	AssistantToolNamePostmortemSearch                   AssistantToolName = "postmortem_search"
	AssistantToolNamePostmortemGet                      AssistantToolName = "postmortem_get"
	AssistantToolNamePostmortemGenerate                 AssistantToolName = "postmortem_generate"
	AssistantToolNameTargetResolve                      AssistantToolName = "target_resolve"
	AssistantToolNameIncidentContextGet                 AssistantToolName = "incident_context_get"
)

// IsTraceTool identifies reads whose inputs and results must stay out of telemetry and stored tool history.
func IsTraceTool(name string) bool {
	switch strings.TrimSpace(name) {
	case string(AssistantToolNameTraceGet), string(AssistantToolNameTraceSearch),
		string(AssistantToolNameTraceServiceList), string(AssistantToolNameTraceOperationList):
		return true
	}
	return false
}

// NormalizeAssistantToolAllowlist returns the configured tool names. An empty set permits every tool.
func NormalizeAssistantToolAllowlist(names []string) map[string]struct{} {
	allowed := make(map[string]struct{}, len(names))
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			allowed[name] = struct{}{}
		}
	}
	return allowed
}

// AssistantSpec configures AI assistant behavior.
type AssistantSpec struct {
	// Enabled toggles assistant API and UI visibility.
	Enabled bool `yaml:"enabled"`
	// Tools contains a list of allowed tool names. Empty means all built-in tools.
	Tools []string `yaml:"tools"`
	// SystemPrompt is an extra system instruction appended to built-in safety prompt.
	SystemPrompt string `yaml:"systemPrompt"`
	// Model contains LLM provider configuration.
	Model AssistantModelSpec `yaml:"model"`
	// Conversation contains assistant conversation storage settings.
	Conversation AssistantConversationSpec `yaml:"conversation"`
}

// AssistantModelSpec contains model-level settings.
type AssistantModelSpec struct {
	// Name is a model identifier used for chat completion.
	Name string `yaml:"name"`
	// EmbeddingName selects the embedding model; empty disables embeddings and uses lexical retrieval.
	EmbeddingName string `yaml:"embeddingName"`
	// OpenAI contains OpenAI-compatible endpoint and auth settings.
	OpenAI AssistantOpenAISpec `yaml:"openai"`
}

// AssistantOpenAISpec contains OpenAI-compatible transport settings.
type AssistantOpenAISpec struct {
	// BaseURL is an OpenAI-compatible API base URL.
	BaseURL string `yaml:"baseUrl"`
	// APIToken is a path to file containing API token.
	APIToken specw.File `yaml:"apiTokenPath"`
	// OrganizationID is an optional OpenAI organization identifier.
	OrganizationID string `yaml:"organizationId"`
	// Temperature is a model temperature value in [0, 2].
	Temperature string `yaml:"temperature"`
	// MaxTokens is a max generated token count.
	MaxTokens int `yaml:"maxTokens"`
	// ReasoningEffort selects the reasoning effort; empty leaves the provider default.
	ReasoningEffort string `yaml:"reasoningEffort"`
}

// AssistantConversationSpec contains conversation settings.
type AssistantConversationSpec struct {
	// Storage configures conversation storage implementation.
	Storage AssistantConversationStorageSpec `yaml:"storage"`
}

// AssistantConversationStorageSpec contains storage configuration.
type AssistantConversationStorageSpec struct {
	// InMemory configures in-memory conversation storage.
	InMemory AssistantConversationInMemoryStorageSpec `yaml:"inMemory"`
}

// AssistantConversationInMemoryStorageSpec contains in-memory storage settings.
type AssistantConversationInMemoryStorageSpec struct {
	// TTL is a dialog retention duration for in-memory storage.
	TTL specw.Duration `yaml:"ttl"`
}
