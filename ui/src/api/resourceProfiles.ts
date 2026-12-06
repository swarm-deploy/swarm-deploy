import { apiRequest } from "./client";

export type ResourceWindow = "1h" | "24h" | "7d";
export type ConsumerSort = "mem_max" | "cpu_max" | "oom_kills";

export interface ResourceUsage {
  cpu_avg: number;
  cpu_p95: number;
  cpu_max: number;
  cpu_throttled_ratio: number;
  mem_avg_mb: number;
  mem_p95_mb: number;
  mem_max_mb: number;
}
export interface LeakingContainer {
  container_id: string;
  task_id: string;
  node_id: string;
  slope_mb_per_hour: number;
  r_squared: number;
}
export interface NodeHeadroom {
  total_cpu: number;
  free_cpu: number;
  total_mem_mb: number;
  free_mem_mb: number;
}
export interface ResourceProfile {
  service_name: string;
  configured: {
    cpu_limit: number;
    cpu_reservation: number;
    mem_limit_mb: number;
    mem_reservation_mb: number;
    replicas: number;
    mode: string;
  };
  usage: ResourceUsage;
  signals: {
    oom_kills_total: number;
    mem_trend: string;
    mem_skew_ratio: number;
    cpu_skew_ratio: number;
    leaking_containers: LeakingContainer[];
  };
  placement_headroom: {
    eligible_nodes_count: number;
    min_free_mem_mb: number;
    max_free_mem_mb: number;
    min_free_cpu: number;
    max_free_cpu: number;
  };
  observed_containers: number;
  active_tasks_max: number;
  container_detail_from?: string;
  container_detail_through?: string;
  nodes_headroom: { node_id: string; collected_at: string; headroom: NodeHeadroom }[];
}
export interface ContainerMetadata {
  container_id: string;
  kind: string;
  workload_name: string;
  task_id: string;
  slot: number;
  node_id: string;
}
export interface TimelinePoint {
  bucket_ts: string;
  cpu_avg: number;
  cpu_max: number;
  cpu_throttled_ratio: number;
  mem_avg_mb: number;
  mem_max_mb: number;
  oom_kills: number;
}
export interface ContainerTimeline {
  container: ContainerMetadata;
  points: TimelinePoint[];
}
export interface TopConsumer {
  container: ContainerMetadata;
  mem_max_mb: number;
  cpu_max: number;
  oom_kills: number;
}
export interface NodeTopConsumers {
  headroom?: NodeHeadroom;
  containers: TopConsumer[];
}

export function fetchServiceResourceProfile(service: string, window: ResourceWindow = "24h"): Promise<ResourceProfile> {
  return apiRequest(`/api/v1/swarm/services/${encodeURIComponent(service)}/resource-profile?${new URLSearchParams({ window })}`);
}

export function fetchTaskResourceTimeline(taskId: string, window: ResourceWindow = "24h"): Promise<ContainerTimeline> {
  return apiRequest(`/api/v1/swarm/tasks/${encodeURIComponent(taskId)}/resource-timeline?${new URLSearchParams({ window })}`);
}

export function fetchNodeTopConsumers(nodeId: string, window: ResourceWindow = "1h", limit = 10, sortBy: ConsumerSort = "mem_max"): Promise<NodeTopConsumers> {
  const params = new URLSearchParams({ window, limit: String(limit), sortBy });
  return apiRequest(`/api/v1/nodes/${encodeURIComponent(nodeId)}/top-consumers?${params}`);
}
