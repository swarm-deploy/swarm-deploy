import { apiRequest } from "./client";
import type {
  ClusterInfo,
  ClusterJournalEvent,
  ClusterJournalEventsResponse,
  ClusterJournalSeverity,
  NetworkInfo,
  NetworksResponse,
  NodeInfo,
  NodeLabelCreateRequest,
  NodeLabelUpdateRequest,
  NodesResponse,
} from "./types";

export function fetchClusterInfo(): Promise<ClusterInfo> {
  return apiRequest<ClusterInfo>("/api/v1/cluster");
}

export function fetchNodes(): Promise<NodesResponse> {
  return apiRequest<NodesResponse>("/api/v1/nodes");
}

export function fetchNode(nodeID: string): Promise<NodeInfo> {
  return apiRequest<NodeInfo>(`/api/v1/nodes/${encodeURIComponent(nodeID)}`);
}

export function addNodeLabel(nodeID: string, request: NodeLabelCreateRequest): Promise<void> {
  return apiRequest<void>(`/api/v1/nodes/${encodeURIComponent(nodeID)}/labels`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
    },
    body: JSON.stringify(request),
  });
}

export function updateNodeLabel(nodeID: string, key: string, request: NodeLabelUpdateRequest): Promise<void> {
  return apiRequest<void>(`/api/v1/nodes/${encodeURIComponent(nodeID)}/labels/${encodeURIComponent(key)}`, {
    method: "PUT",
    headers: {
      "Content-Type": "application/json",
    },
    body: JSON.stringify(request),
  });
}

export function deleteNodeLabel(nodeID: string, key: string): Promise<void> {
  return apiRequest<void>(`/api/v1/nodes/${encodeURIComponent(nodeID)}/labels/${encodeURIComponent(key)}`, {
    method: "DELETE",
  });
}

export interface FetchNetworksOptions {
  stacks?: string[];
}

export function fetchNetworks(options: FetchNetworksOptions = {}): Promise<NetworksResponse> {
  const params = new URLSearchParams();
  for (const stack of options.stacks ?? []) {
    params.append("stack", stack);
  }

  const query = params.toString();
  return apiRequest<NetworksResponse>(`/api/v1/networks${query ? `?${query}` : ""}`);
}

export function fetchNetwork(networkID: string): Promise<NetworkInfo> {
  return apiRequest<NetworkInfo>(`/api/v1/networks/${encodeURIComponent(networkID)}`);
}

export interface FetchClusterJournalEventsOptions {
  from: string;
  nodeIDs?: string[];
  stackNames?: string[];
  serviceNames?: string[];
  taskIDs?: string[];
  objectTypes?: string[];
  minimumSeverity?: ClusterJournalSeverity;
  limit?: number;
  cursor?: string;
}

export function fetchClusterJournalEvents(
  options: FetchClusterJournalEventsOptions,
): Promise<ClusterJournalEventsResponse> {
  const params = new URLSearchParams({ from: options.from });
  for (const nodeID of options.nodeIDs ?? []) params.append("node_id", nodeID);
  for (const stackName of options.stackNames ?? []) params.append("stack_name", stackName);
  for (const serviceName of options.serviceNames ?? []) params.append("service_name", serviceName);
  for (const taskID of options.taskIDs ?? []) params.append("task_id", taskID);
  for (const objectType of options.objectTypes ?? []) params.append("object_type", objectType);
  if (options.minimumSeverity) params.set("minimum_severity", options.minimumSeverity);
  if (options.limit) params.set("limit", String(options.limit));
  if (options.cursor) params.set("cursor", options.cursor);
  return apiRequest<ClusterJournalEventsResponse>(`/api/v1/cluster/events?${params}`);
}

export function fetchClusterJournalEvent(id: string): Promise<ClusterJournalEvent> {
  return apiRequest<ClusterJournalEvent>(`/api/v1/cluster/events/${encodeURIComponent(id)}`);
}
