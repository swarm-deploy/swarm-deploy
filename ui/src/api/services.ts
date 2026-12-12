import { apiRequest } from "./client";
import type {
  ServiceRealtimeResponse,
  ServicesResponse,
  SwarmServicesResponse,
  SwarmTaskDetails,
} from "./types";

export function fetchServices(options: { stack?: string } = {}): Promise<ServicesResponse> {
  const params = new URLSearchParams();
  if (options.stack !== undefined) params.set("stack", options.stack);
  const query = params.toString();
  return apiRequest<ServicesResponse>(`/api/v1/services${query ? `?${query}` : ""}`);
}

export function fetchSwarmServices(options: { nodeIDs?: string[] } = {}): Promise<SwarmServicesResponse> {
  const params = new URLSearchParams();
  for (const id of options.nodeIDs ?? []) params.append("node_id", id);
  const query = params.toString();
  return apiRequest<SwarmServicesResponse>(`/api/v1/swarm/services${query ? `?${query}` : ""}`);
}

export function fetchSwarmServiceTasks(serviceIDOrName: string): Promise<ServiceRealtimeResponse> {
  return apiRequest<ServiceRealtimeResponse>(
    `/api/v1/swarm/services/${encodeURIComponent(serviceIDOrName)}/tasks`,
  );
}

export function fetchSwarmTask(taskID: string): Promise<SwarmTaskDetails> {
  return apiRequest<SwarmTaskDetails>(`/api/v1/swarm/tasks/${encodeURIComponent(taskID)}`);
}

export function scaleSwarmService(serviceID: string, replicas: number): Promise<void> {
  return apiRequest<void>(`/api/v1/swarm/services/${encodeURIComponent(serviceID)}/replicas`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ replicas }),
  });
}

export function restartSwarmService(serviceID: string): Promise<void> {
  return apiRequest<void>(`/api/v1/swarm/services/${encodeURIComponent(serviceID)}/restart`, { method: "POST" });
}
