export interface SyncInfo {
  last_poll?: {
    at?: string;
    result?: "updated" | "no_change" | "error";
    error?: string;
  };
  last_webhook?: {
    event_id?: string;
    at?: string;
    queued?: boolean;
  };
  last_revision?: string;
}

export interface StackStatus {
  synced: number;
  out_of_synced: number;
}

export interface StackView {
  deletion_id?: string;
  deletion_status?: "pending" | "confirmed" | "failed";
  name: string;
  compose_file: string;
  status: StackStatus;
  last_error?: string;
  last_commit?: string;
  last_deploy_at?: string;
  source_digest?: string;
  effectively_paused_services?: number;
  stack_pause_active?: boolean;
}

export type GitOpsStackProjection = Omit<StackView, "name">;

export interface StackDetailsResponse {
  name: string;
  gitops: GitOpsStackProjection | null;
}

export type SyncPauseScope = "stack" | "service";
export type EffectiveSyncPauseSource = "stack" | "service" | "both";

export interface SyncPauseRecord {
  scope: SyncPauseScope;
  stack: string;
  service?: string;
  expires_at: string | null;
}

export interface StackSyncPausesResponse {
  stack_pause?: SyncPauseRecord;
  service_pauses: SyncPauseRecord[];
  effective_services: { service: string; source: EffectiveSyncPauseSource }[];
  effectively_paused_services: number;
}

export interface ServiceSyncPauseResponse {
  stack_pause?: SyncPauseRecord;
  service_pause?: SyncPauseRecord;
  effective_paused: boolean;
  effective_source?: EffectiveSyncPauseSource;
}

export interface StacksResponse {
  stacks: StackView[];
  sync: SyncInfo;
}

export interface StackManifestosResponse {
  desired: string;
  live: string;
}

export interface GitCommitDetailsResponse {
  full_hash: string;
  author: string;
  message: string;
  date: string;
  changed_files: string[];
}

export type ServiceType =
  | "application"
  | "monitoring"
  | "delivery"
  | "reverseProxy"
  | "database"
  | "secretManager"
  | "cronManager"
  | "deploymentManagementSystem"
  | "mcp";
export type ServiceSyncStatus = "Synced" | "OutOfSync" | "unknown";

export interface WebRoute {
  domain: string;
  address: string;
  port: string;
}

export interface ServiceInfo {
  docker_id?: string;
  full_name?: string;
  managed?: boolean;
  name: string;
  stack: string;
  sync_status: ServiceSyncStatus;
  sync_error?: string;
  type: ServiceType;
  type_title: string;
  image: string;
  image_version: string;
  description?: string;
  repository_url?: string;
  web_routes?: WebRoute[];
}

export interface ServicesResponse {
  services: ServiceInfo[];
}

export interface SwarmServiceReplicas {
  running: number;
  desired: number;
}

export interface SwarmService {
  id: string;
  name: string;
  full_name: string;
  stack: string;
  image: string;
  mode: string;
  cron: boolean;
  replicas: SwarmServiceReplicas;
  configured_replicas?: number;
  updated_at: string;
  created_at?: string;
  endpoint_mode?: string;
  published_ports?: Array<{ published_port: number; target_port: number; protocol: string }>;
  update_parallelism?: number;
  network_targets?: string[];
}

export interface SwarmServicesResponse {
  services: SwarmService[];
}

export interface EnvironmentVariable {
  name: string;
  value: string;
  encoded: boolean;
}

export interface SwarmTaskResources {
  nano_cpus: number;
  memory_bytes: number;
}

export interface SwarmTaskDetails {
  id: string;
  service_id: string;
  node_id: string;
  slot: number;
  desired_state: string;
  current_state: string;
  error?: string;
  created_at: string;
  updated_at: string;
  container_id: string;
  exit_code?: number;
  image: string;
  environment: EnvironmentVariable[];
  reservations?: SwarmTaskResources;
  limits?: SwarmTaskResources;
}

export type GraphNodeKind = ServiceType;

export interface GraphNode {
  name: string;
  kind: GraphNodeKind;
  endpoints: string[];
  depends: string[];
}

export interface GraphResponse {
  nodes: GraphNode[];
}

export interface QueueResponse {
  queued: boolean;
}

export interface CurrentUserResponse {
  name: string;
}

export type EventSeverity = "info" | "warn" | "error" | "alert";
export type EventCategory = "sync" | "security" | "swarm";

export interface EventHistoryItem {
  id: string;
  type: string;
  severity: EventSeverity;
  category: EventCategory;
  created_at: string;
  message: string;
  details?: Record<string, string>;
}

export interface EventHistoryResponse {
  events: EventHistoryItem[];
  nextCursor?: string;
}

export interface EventFilterService {
  stack_name: string;
  service_name: string;
}

export interface EventFilterOptions {
  stacks: string[];
  services: EventFilterService[];
}

export interface ClusterInfo {
  journal_enabled: boolean;
}

export type ClusterJournalSeverity = "info" | "warning" | "error" | "critical";

export interface ClusterJournalEvent {
  id: string;
  producer_id: string;
  node_id: string;
  sequence: number;
  occurred_at: string;
  received_at: string;
  source: string;
  scope: string;
  object_type: string;
  action: string;
  actor_id: string;
  actor_name: string;
  stack_name: string;
  service_name: string;
  task_id: string;
  task_name: string;
  container_id: string;
  image: string;
  exit_code?: number;
  attributes: Record<string, string>;
  severity: ClusterJournalSeverity;
  severity_reason: string;
  classifier: string;
}

export interface ClusterJournalEventsResponse {
  events: ClusterJournalEvent[];
  nextCursor?: string;
}

export type AlertStatus = "open" | "resolved";

export interface AlertResolution {
  reason: "recovered" | "resource_removed";
  message: string;
  eventId: string;
}

export interface AlertFinding {
  code: string;
  summary: string;
  detectedAt: string;
}

export interface Alert {
  id: string;
  fingerprint: string;
  kind:
    | "sync_failed"
    | "stack_deletion_failed"
    | "node_disconnected"
    | "git_repository_unavailable"
    | "service_drift"
    | "messenger_unavailable"
    | "messenger_misconfigured";
  resourceType: "stack" | "node" | "repository" | "service" | "messenger";
  resourceId: string;
  status: AlertStatus;
  title: string;
  message: string;
  failureStage?: string;
  errorCode?: string;
  findings?: AlertFinding[];
  deploymentId?: string;
  commit?: string;
  occurrences: number;
  openedAt: string;
  updatedAt: string;
  openEventId: string;
  latestEventId: string;
  resolvedAt?: string;
  resolution?: AlertResolution;
}

export interface AlertsResponse {
  alerts: Alert[];
}

export type RecommendationSeverity = "high" | "medium" | "low";
export interface RecommendationSubject {
  stack: string;
  service: string;
}

export interface RecommendationSource {
  file: string;
  digest: string;
  commit: string;
}

export interface Recommendation {
  severity: RecommendationSeverity;
  type: string;
  source: RecommendationSource;
  subject: RecommendationSubject;
  title: string;
  recommendation: string;
  created_at: string;
}

export interface RecommendationsResponse {
  recommendations: Recommendation[];
}

export interface ServiceSpecSecretResponse {
  secret_id?: string;
  secret_name: string;
  target?: string;
  secret?: SecretInfo;
}

export interface ServiceSpecNetworkResponse {
  target: string;
  aliases?: string[];
}

export interface ServiceSpecLabelsResponse {
  docker?: Record<string, string>;
  swarm_deploy?: Record<string, string>;
  custom?: Record<string, string>;
}

export interface ServiceSpecResponse {
  image: string;
  mode: string;
  configs?: Array<{ config_id?: string; config_name: string; target?: string }>;
  replicas: number;
  requested_ram_bytes: number;
  requested_cpu_nano: number;
  limit_ram_bytes: number;
  limit_cpu_nano: number;
  labels?: ServiceSpecLabelsResponse;
  secrets?: ServiceSpecSecretResponse[];
  network?: ServiceSpecNetworkResponse[];
}

export interface ServiceLink {
  type: string;
  url: string;
}

export interface ServiceStatusResponse {
  stack: string;
  service: string;
  spec: ServiceSpecResponse;
  links: ServiceLink[];
}

export interface ServiceRealtimeTask {
  id: string;
  slot: number;
  node: string;
  node_name?: string;
  desired_state: string;
  created_at?: string;
  updated_at?: string;
  current_state: string;
  container_id: string;
  exit_code?: number;
  error?: string;
}

export interface ServiceRealtimeResponse {
  tasks: ServiceRealtimeTask[];
}

export type TaskLogLevel = "TRACE" | "DEBUG" | "INFO" | "WARN" | "ERROR" | "FATAL";

export interface TaskLogEvent {
  timestamp: string;
  stream: "stdout" | "stderr" | string;
  level?: TaskLogLevel;
  message: string;
  attributes?: Record<string, unknown>;
  raw_message?: string;
}

export interface TaskLogCountsEvent {
  counts: Partial<Record<TaskLogLevel, number>>;
}

export type ServiceDeploymentStatus = "running" | "succeeded" | "failed" | "interrupted" | "superseded";

export interface ServiceDeploymentResponse {
  id: string;
  created_at: string;
  status: ServiceDeploymentStatus;
  image: string;
  image_version: string;
  image_digest?: string;
  message?: string;
  commit?: string;
  application_revision?: string;
}

export interface ServiceDeploymentsResponse {
  deployments: ServiceDeploymentResponse[];
}

export interface NodeInfo {
  id: string;
  hostname: string;
  status: string;
  availability: string;
  manager_status: string;
  engine_version: string;
  platform_os: string;
  platform_architecture: string;
  addr: string;
  cpu_nano: number;
  memory_bytes: number;
  labels?: Record<string, string>;
}

export interface NodesResponse {
  nodes: NodeInfo[];
}

export interface NodeLabelCreateRequest {
  key: string;
  value: string;
}

export interface NodeLabelUpdateRequest {
  value: string;
}

export interface NetworkInfo {
  id: string;
  name: string;
  scope: string;
  driver: string;
  internal: boolean;
  attachable: boolean;
  ingress: boolean;
  labels?: Record<string, string>;
  options?: Record<string, string>;
  stack_name?: string;
  managed: boolean;
  ipam?: Array<{ subnet?: string; gateway?: string; ip_range?: string; aux_addresses?: Record<string, string> }>;
  created_at?: string;
  enable_ipv4?: boolean;
  enable_ipv6?: boolean;
  config_only?: boolean;
  config_from?: string;
  ipam_driver?: string;
  services?: Array<{ name: string; vip?: string }>;
  peers?: Array<{ name: string; ip: string }>;
}

export interface NetworksResponse {
  networks: NetworkInfo[];
}

export interface SecretExternalInfo {
  path?: string;
  version_id?: string;
}

export interface SecretInfo {
  id: string;
  name: string;
  description?: string;
  version_id: number;
  created_at: string;
  external?: SecretExternalInfo;
  used_by?: SecretServiceUsage[];
}

export interface SecretsResponse {
  secrets: SecretInfo[];
}

export interface CreateSecretRequest {
  name: string;
  value: string;
  description?: string;
}

export interface CreateSecretResponse {
  id: string;
  name: string;
}

export interface SecretManagerProvider {
  name: string;
  links?: SecretManagerProviderLinks;
}

export interface SecretManagerProviderLinks {
  doc?: string;
  manager?: string;
}

export interface SecretManagerInfo {
  stack: string;
  service: string;
  kind: string;
  controllable: boolean;
  available: boolean;
  version?: string;
  provider?: SecretManagerProvider;
  last_sync_at?: string;
  next_sync_at?: string;
  error?: string;
}

export interface SecretManagersResponse {
  secret_managers: SecretManagerInfo[];
}

export interface SecretManagerSyncResponse {
  created: number;
  updated: number;
  removed: number;
  unchanged: number;
  secret?: SynchronizedSecretIdentity;
}

export interface SynchronizedSecretIdentity {
  id: string;
  name: string;
}

export interface CreateExternalSecretRequest {
  path: string;
  value: string;
  key?: string;
  description?: string;
}

export interface CreateExternalSecretResponse {
  path: string;
  manager_url?: string;
}

export interface SecretDetailsResponse {
  id: string;
  name: string;
  version_id: number;
  created_at: string;
  updated_at: string;
  driver?: string;
  labels?: Record<string, string>;
  external?: SecretExternalInfo;
  used_by?: SecretServiceUsage[];
}

export interface SecretServiceUsage {
  stack: string;
  service: string;
  target?: string;
}

export type SearchResultKind = "service" | "secret" | "stack";
export type SearchResultMatch = "service_name" | "service_web_route" | "secret_name" | "stack_name";

export interface SearchResult {
  kind: SearchResultKind;
  match: SearchResultMatch;
  label: string;
  stack?: string;
  service?: string;
  secret_name?: string;
}

export interface SearchResponse {
  results: SearchResult[];
}

export type AssistantActivityStatus = "in_progress" | "completed" | "failed" | "cancelled";

type JSONValue = string | number | boolean | null | JSONValue[] | { [key: string]: JSONValue };

export interface AssistantActivity {
  id: string;
  tool: string;
  title: string;
  arguments: Record<string, JSONValue>;
  status: AssistantActivityStatus;
  duration_ms?: number;
}

export type AssistantStatus = "cancelled" | "in_progress" | "completed" | "failed" | "rejected" | "disabled";

export type AssistantContextPage = "secrets" | "deployments" | "cluster" | "realtime" | "events";

export type AssistantMessageContext =
  | { type: "stack"; params: { stack: string } }
  | { type: "service"; params: { stack: string; service: string } }
  | { type: "deployment"; params: { deployment_id: string; attempt_id?: string } }
  | { type: "commit"; params: { commit: string } }
  | { type: "alert"; params: { alert_id: string } }
  | { type: "node"; params: { node_id: string } }
  | { type: "task"; params: { task_id: string } }
  | { type: "secret"; params: { secret_name: string } }
  | { type: "network"; params: { network_name: string } }
  | { type: "page"; params: { page: AssistantContextPage } };

export interface AssistantChatRequest {
  title?: string;
  context?: AssistantMessageContext[];
  conversation_id?: string;
  request_id?: string;
  message?: string;
  read_only?: boolean;
  wait_timeout_ms?: number;
}

export interface AssistantChatResponse {
  cancellable?: boolean;
  status: AssistantStatus;
  request_id: string;
  conversation_id: string;
  read_only?: boolean;
  outcome?: string;
  restriction?: string;
  operation?: string;
  answer?: string;
  answer_sequence?: number;
  error_message?: string;
  poll_after_ms?: number;
  progress?: string;
  activity?: AssistantActivity[];
  navigation?: AssistantNavigation[];
  selection?: AssistantSelection;
  artifacts?: AssistantArtifact[];
}

export interface AssistantNavigation {
  type: "cron_history";
  label: string;
  url: string;
  stack?: string;
  service: string;
  run_id?: string;
}

export interface AssistantArtifact {
  id?: string;
  type: string;
  label: string;
  url?: string;
  summary?: string;
  created_at?: string;
}

export interface AssistantArtifactCatalogItem {
  id: string;
  type: string;
  label: string;
  summary: string;
  url: string;
  source_chat_id: string;
  source_chat_title: string;
  turn_sequence?: number;
  occurred_at?: string;
  created_at?: string;
  updated_at?: string;
}

export interface AssistantArtifactsResponse {
  artifacts: AssistantArtifactCatalogItem[];
  next_cursor?: string;
}

export interface AssistantTokenUsage {
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
}

export type AssistantUsageInterval = "daily" | "weekly" | "monthly";

export interface AssistantUsageQuery {
  from: string;
  to: string;
  interval: AssistantUsageInterval;
}

export interface AssistantUsageBucket extends AssistantTokenUsage {
  start: string;
}

export interface AssistantUsageResponse {
  buckets: AssistantUsageBucket[];
}

export interface AssistantChatSummary {
  id: string;
  unread: boolean;
  read_only: boolean;
  incident_investigation: boolean;
  title: string;
  created_at: string;
  updated_at: string;
  token_usage?: AssistantTokenUsage;
  primary_artifact?: AssistantArtifact;
}

export interface AssistantChatsResponse {
  chats: AssistantChatSummary[];
}

export interface AssistantChatTitleResponse {
  title: string;
}

export interface AssistantSuggestion {
  id: string;
  title: string;
  prompt: string;
  context?: AssistantMessageContext[];
}

export interface AssistantSuggestionsResponse {
  suggestions: AssistantSuggestion[];
}

export interface AssistantChatMessage {
  context?: AssistantMessageContext[];
  sequence: number;
  created_at?: string;
  role: "user" | "assistant" | "system";
  content: string;
  activity?: AssistantActivity[];
  navigation?: AssistantNavigation[];
  selection?: AssistantSelection;
  artifacts?: AssistantArtifact[];
}

export interface AssistantSelection {
  options: AssistantSelectionOption[];
}

export interface AssistantSelectionOption {
  label: string;
  description?: string;
  value: string;
}

export interface AssistantActiveChatRequest {
  cancellable?: boolean;
  request_id: string;
  progress?: string;
  activity?: AssistantActivity[];
}

export interface AssistantChatHistory extends AssistantChatSummary {
  messages: AssistantChatMessage[];
  active_request?: AssistantActiveChatRequest;
}

export interface AssistantPostmortemResource {
  stack: string;
  service: string;
}

export interface AssistantPostmortemTimelineEntry {
  at?: string;
  description: string;
  assumption: boolean;
}

export type AssistantPostmortemCorrectiveActionStatus = "unknown" | "planned" | "in_progress" | "completed";

export interface AssistantPostmortemCorrectiveAction {
  description: string;
  status: AssistantPostmortemCorrectiveActionStatus;
  owner?: string;
  due_at?: string;
}

export interface AssistantPostmortemReferences {
  alert_ids: string[];
  deployment_ids: string[];
}

export interface AssistantPostmortem {
  id: string;
  source_chat_id: string;
  title: string;
  summary: string;
  resources: AssistantPostmortemResource[];
  impact: string;
  timeline: AssistantPostmortemTimelineEntry[];
  root_cause: string;
  resolution: string;
  corrective_actions: AssistantPostmortemCorrectiveAction[];
  references: AssistantPostmortemReferences;
  markdown: string;
  incident_started_at?: string;
  incident_ended_at?: string;
  created_at: string;
  updated_at: string;
}

export interface AssistantPostmortemSummary {
  id: string;
  source_chat_id: string;
  title: string;
  summary: string;
  resources: AssistantPostmortemResource[];
  incident_started_at?: string;
  created_at: string;
  updated_at: string;
}

export interface AssistantPostmortemsResponse {
  postmortems: AssistantPostmortemSummary[];
}
export type DeploymentStatus = "running" | "succeeded" | "failed" | "interrupted" | "superseded";
export type DeploymentPhase = "apply" | "verification" | "cleanup" | "completed";
export type DeploymentStageStatus = "pending" | "running" | "succeeded" | "failed" | "unknown" | "skipped";
export type DeploymentActualStateStatus = "observed" | "unknown";
export type DeploymentComparisonStatus = "known" | "unknown";
export type DeploymentComparisonBasis = "none" | "successful_baseline" | "last_attempt" | "observed_state";
export interface DeploymentChange {
  resourceType: string;
  resourceName: string;
  field: string;
  operation: "added" | "changed" | "removed";
  before?: string;
  after?: string;
  redacted: boolean;
}
export interface DeploymentChangeSummary {
  added: number;
  changed: number;
  removed: number;
  redacted: number;
}
export interface DeploymentResourceSummary {
  services: number;
  configs: number;
  secrets: number;
  networks: number;
  volumes: number;
}
export interface DeploymentSummary {
  id: string;
  stack: string;
  commit: string;
  status: DeploymentStatus;
  phase: DeploymentPhase;
  reason?: string;
  apply_status: DeploymentStageStatus;
  verification_status: DeploymentStageStatus;
  cleanup_status: DeploymentStageStatus;
  actual_state_status: DeploymentActualStateStatus;
  observed_at?: string;
  comparison_basis: DeploymentComparisonBasis;
  comparison_status: DeploymentComparisonStatus;
  basis_deployment_id?: string;
  started_at: string;
  finished_at?: string;
  duration_ms?: number;
  summary: DeploymentChangeSummary;
  resources: DeploymentResourceSummary;
  diff_available: boolean;
  latest_attempt_id: string;
  attempt_count: number;
}
export interface DeploymentAttempt {
  id: string;
  number: number;
  status: Exclude<DeploymentStatus, "superseded">;
  phase: DeploymentPhase;
  reason?: string;
  diagnostic?: string;
  apply_status: DeploymentStageStatus;
  verification_status: DeploymentStageStatus;
  cleanup_status: DeploymentStageStatus;
  actual_state_status: DeploymentActualStateStatus;
  observed_at?: string;
  started_at: string;
  finished_at?: string;
  duration_ms?: number;
  init_jobs: DeploymentInitJobExecution[];
}
export interface DeploymentInitJobExecution {
  ordinal: number;
  service_name: string;
  job_name: string;
  status: "succeeded" | "failed" | "interrupted";
  started_at: string;
  finished_at: string;
  logs_available: boolean;
  logs_truncated: boolean;
}
export interface Deployment extends DeploymentSummary {
  diagnostic?: string;
  configuration_yaml?: string;
  services?: Array<{ name: string; image: string; replicas: string }>;
  changes: DeploymentChange[];
  attempts: DeploymentAttempt[];
}
export interface DeploymentsResponse {
  deployments: DeploymentSummary[];
  next_cursor?: string;
}
export type DeploymentActivityInterval = "daily" | "weekly";
export interface DeploymentActivityBucket {
  start: string;
  succeeded: number;
  failed: number;
  running: number;
  interrupted: number;
  superseded: number;
}
export interface DeploymentActivityResponse {
  buckets: DeploymentActivityBucket[];
}
export interface DeploymentFilterOptions {
  stacks: string[];
  services: Array<{ stack_name: string; service_name: string }>;
}

export interface StackResourceInfo {
  id: string;
  name: string;
}

export interface StackResourcesResponse {
  networks: NetworkInfo[];
  secrets: StackResourceInfo[];
  configs: StackResourceInfo[];
}

export interface DSNSuggestion {
  service_name: string;
  stack: string;
  engine: "postgresql" | "mysql" | null;
  port: number | null;
}

export interface DSNSuggestionsResponse {
  suggestions: DSNSuggestion[];
}
