import { apiRequest, apiTextRequest } from "./client";
import { withWebBasePath } from "../runtimeConfig";
import type {
  Alert,
  AlertsResponse,
  DeploymentsResponse,
  DeploymentActivityInterval,
  DeploymentActivityResponse,
  DeploymentFilterOptions,
  Deployment,
  DeploymentTimelineResponse,
  AlertStatus,
  EventHistoryResponse,
  EventHistoryItem,
  EventFilterOptions,
  GitCommitDetailsResponse,
  QueueResponse,
  RecommendationsResponse,
  ServiceDeploymentsResponse,
  ServiceRealtimeResponse,
  ServiceStatusResponse,
  StackManifestosResponse,
  StacksResponse,
  StackResourcesResponse,
  TaskLogLevel,
} from "./types";

export function fetchAlerts(options: { status?: AlertStatus; limit?: number; stack?: string } = {}): Promise<AlertsResponse> {
  const params = new URLSearchParams();
  if (options.stack) params.set("stack", options.stack);
  if (options.status) {
    params.set("status", options.status);
  }
  if (typeof options.limit === "number") {
    params.set("limit", String(options.limit));
  }

  const query = params.toString();
  return apiRequest<AlertsResponse>(`/api/v1/alerts${query ? `?${query}` : ""}`);
}

export function fetchAlert(id: string): Promise<Alert> {
  return apiRequest<Alert>(`/api/v1/alerts/${encodeURIComponent(id)}`);
}

export interface FetchEventsOptions {
  severities?: string[];
  categories?: string[];
  types?: string[];
  stackNames?: string[];
  serviceNames?: string[];
  since?: string;
  limit?: number;
  cursor?: string;
  sort?: "time" | "severity";
  order?: "asc" | "desc";
}

export function fetchStacks(): Promise<StacksResponse> {
  return apiRequest<StacksResponse>("/api/v1/stacks");
}

export function fetchStackResources(stack: string): Promise<StackResourcesResponse> {
  return apiRequest<StackResourcesResponse>(`/api/v1/stacks/${encodeURIComponent(stack)}/resources`);
}

export function fetchStackDeploymentActivity(
  stack: string,
  interval: DeploymentActivityInterval = "weekly",
): Promise<DeploymentActivityResponse> {
  const encodedStack = encodeURIComponent(stack);
  return apiRequest<DeploymentActivityResponse>(
    `/api/v1/stacks/${encodedStack}/deployments/activity?interval=${encodeURIComponent(interval)}`,
  );
}

export function fetchGitCommit(commitHash: string): Promise<GitCommitDetailsResponse> {
  const encodedCommitHash = encodeURIComponent(commitHash);
  return apiRequest<GitCommitDetailsResponse>(`/api/v1/git/commits/${encodedCommitHash}`);
}

export function triggerSync(): Promise<QueueResponse> {
  return apiRequest<QueueResponse>("/api/v1/sync", {
    method: "POST",
  });
}

export function fetchEvents(options: FetchEventsOptions = {}): Promise<EventHistoryResponse> {
  const params = new URLSearchParams();
  for (const severity of options.severities ?? []) {
    params.append("severities", severity);
  }
  for (const category of options.categories ?? []) {
    params.append("categories", category);
  }
  for (const type of options.types ?? []) {
    params.append("types", type);
  }
  for (const stackName of options.stackNames ?? []) {
    params.append("stack_name", stackName);
  }
  for (const serviceName of options.serviceNames ?? []) {
    params.append("service_name", serviceName);
  }
  if (options.since) {
    params.set("since", options.since);
  }
  if (typeof options.limit === "number") {
    params.set("limit", String(options.limit));
  }
  if (options.cursor) {
    params.set("cursor", options.cursor);
  }
  if (options.sort) {
    params.set("sort", options.sort);
  }
  if (options.order) {
    params.set("order", options.order);
  }

  const query = params.toString();
  return apiRequest<EventHistoryResponse>(`/api/v1/events${query ? `?${query}` : ""}`);
}

export function fetchEvent(id: string): Promise<EventHistoryItem> {
  return apiRequest<EventHistoryItem>(`/api/v1/events/${encodeURIComponent(id)}`);
}

export function fetchEventFilters(): Promise<EventFilterOptions> {
  return apiRequest<EventFilterOptions>("/api/v1/events/filters");
}

export function fetchRecommendations(options: { stack?: string; limit?: number } = {}): Promise<RecommendationsResponse> {
  const params = new URLSearchParams();
  if (options.stack) {
    params.set("stack", options.stack);
  }
  if (typeof options.limit === "number") {
    params.set("limit", String(options.limit));
  }

  const query = params.toString();
  return apiRequest<RecommendationsResponse>(`/api/v1/recommendations${query ? `?${query}` : ""}`);
}

export function fetchServiceStatus(stackName: string, serviceName: string): Promise<ServiceStatusResponse> {
  const encodedStack = encodeURIComponent(stackName);
  const encodedService = encodeURIComponent(serviceName);
  return apiRequest<ServiceStatusResponse>(`/api/v1/stacks/${encodedStack}/services/${encodedService}`);
}

export function fetchServiceDeployments(
  stackName: string,
  serviceName: string,
  limit?: number,
): Promise<ServiceDeploymentsResponse> {
  const encodedStack = encodeURIComponent(stackName);
  const encodedService = encodeURIComponent(serviceName);
  const query = typeof limit === "number" ? `?limit=${encodeURIComponent(String(limit))}` : "";
  return apiRequest<ServiceDeploymentsResponse>(
    `/api/v1/stacks/${encodedStack}/services/${encodedService}/deployments${query}`,
  );
}

export function fetchServiceRealtime(serviceIDOrName: string): Promise<ServiceRealtimeResponse> {
  const encodedService = encodeURIComponent(serviceIDOrName);
  return apiRequest<ServiceRealtimeResponse>(`/api/v1/swarm/services/${encodedService}/tasks`);
}

export interface OpenTaskLogsOptions {
  follow?: boolean;
  tail?: number;
  parse?: boolean;
  levels?: TaskLogLevel[];
  since?: string;
  until?: string;
}

export function openTaskLogsStream(taskID: string, options: OpenTaskLogsOptions = {}): EventSource {
  const encodedTaskID = encodeURIComponent(taskID);
  const params = new URLSearchParams();
  params.set("follow", String(options.follow ?? true));
  params.set("tail", String(options.tail ?? 200));
  if (options.parse) {
    params.set("parse", "true");
    for (const level of options.levels ?? []) {
      params.append("levels", level);
    }
  }
  if (options.since) {
    params.set("since", options.since);
  }
  if (options.until) {
    params.set("until", options.until);
  }

  return new EventSource(withWebBasePath(`/api/tasks/${encodedTaskID}/logs?${params.toString()}`));
}

export function fetchStackManifestos(stackName: string): Promise<StackManifestosResponse> {
  const encodedStack = encodeURIComponent(stackName);
  return apiRequest<StackManifestosResponse>(`/api/v1/stacks/${encodedStack}/manifestos`);
}
export function fetchDeployment(id: string): Promise<Deployment> {
  return apiRequest<Deployment>(`/api/v1/deployments/${encodeURIComponent(id)}`);
}

export function fetchDeploymentTimeline(id: string): Promise<DeploymentTimelineResponse> {
  return apiRequest<DeploymentTimelineResponse>(`/api/v1/deployments/${encodeURIComponent(id)}/timeline`);
}

export function fetchDeploymentInitJobLogs(deploymentID: string, attemptID: string, ordinal: number): Promise<string> {
  return apiTextRequest(
    `/api/v1/deployments/${encodeURIComponent(deploymentID)}`
    + `/attempts/${encodeURIComponent(attemptID)}/init-jobs/${encodeURIComponent(String(ordinal))}/logs`,
  );
}

export function fetchDeployments(options: {
  stack?: string | string[];
  serviceName?: string | string[];
  limit?: number;
  cursor?: string;
} = {}): Promise<DeploymentsResponse> {
  const params = new URLSearchParams();
  const stacks = Array.isArray(options.stack) ? options.stack : options.stack ? [options.stack] : [];
  const services = Array.isArray(options.serviceName) ? options.serviceName : options.serviceName ? [options.serviceName] : [];
  for (const stack of stacks) params.append("stack", stack);
  for (const service of services) params.append("service_name", service);
  if (options.limit) params.set("limit", String(options.limit));
  if (options.cursor) params.set("cursor", options.cursor);
  return apiRequest<DeploymentsResponse>(`/api/v1/deployments?${params}`);
}

export function fetchDeploymentFilters(): Promise<DeploymentFilterOptions> {
  return apiRequest<DeploymentFilterOptions>("/api/v1/deployments/filters");
}
