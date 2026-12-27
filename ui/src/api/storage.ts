import { apiRequest } from "./client";

export interface SnapshotState {
  collected_at: string;
  stale: boolean;
}

interface StorageState {
  node_id: string;
  filesystems_state?: SnapshotState;
  volumes_state?: SnapshotState;
}

export interface StorageNode extends StorageState {
  hostname: string;
  expected: boolean;
  capacity_incomplete: boolean;
  total_disk_bytes: number;
  available_disk_bytes: number;
  max_fs_usage_percent?: number;
  min_days_to_full?: number;
  unused_bytes: number;
  has_read_only_fs: boolean;
}

export interface StorageOverview {
  nodes: StorageNode[];
  expected_nodes: number;
  fresh_filesystems_nodes: number;
  fresh_volumes_nodes: number;
  total_disk_bytes: number;
  used_disk_bytes: number;
  available_disk_bytes: number;
  total_volumes_bytes: number;
  total_volumes_count: number;
  measured_volumes_count: number;
  unused_bytes: number;
  unused_volumes_count: number;
  measured_unused_volumes_count: number;
}

export interface FilesystemProfile {
  current: {
    device: string;
    mount_point: string;
    fs_type: string;
    total_bytes: number;
    used_bytes: number;
    available_bytes: number;
    inodes_total: number;
    inodes_used: number;
    inodes_free: number;
    read_only: boolean;
  };
  usage_percent?: number;
  inode_usage_percent?: number;
  days_to_full?: number;
  growth_bytes_per_day_7d?: number;
  volumes_bytes?: number;
  unattributed_bytes?: number;
  breakdown_unavailable_reason?: string;
}

export const volumeStatuses = ["IN_USE", "ATTACHED_STOPPED", "UNUSED"] as const;

export interface VolumeSummary {
  node_id: string;
  volume_name: string;
  driver: string;
  fs_mount_point?: string;
  status: typeof volumeStatuses[number] | "UNSPECIFIED";
  sizing_status: string;
  size_bytes?: number;
  inode_count?: number;
  growth_bytes_per_day_7d?: number;
  sized_at?: string;
  volumes_state?: SnapshotState;
  attachments: {
    container_id: string;
    container_name: string;
    stack_name: string;
    service_name: string;
    destination: string;
    rw: boolean;
    container_running: boolean;
  }[];
  references_available: boolean;
  references: {
    stack_name: string;
    service_name: string;
    matching_node_ids: string[];
    placement: string;
  }[];
}

export interface NodeStorage extends StorageState {
  filesystems: FilesystemProfile[];
  volumes: VolumeSummary[];
}

export interface VolumeProfile {
  summary: VolumeSummary;
  parent_filesystem?: FilesystemProfile;
  filesystems_state?: SnapshotState;
  timeline: { timestamp: string; size_bytes: number; inode_count: number }[];
}

const storage = "/api/v1/swarm/storage";
const nodeStorage = (id: string) => `/api/v1/swarm/nodes/${encodeURIComponent(id)}/storage`;

export function fetchStorageOverview() {
  return apiRequest<StorageOverview>(storage);
}

export function fetchStorageNode(id: string) {
  return apiRequest<NodeStorage>(nodeStorage(id));
}

export function fetchVolumes(filters: { node_id: string; stack_name: string; service_name: string; status: string }, signal: AbortSignal) {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(filters)) {
    if (value.trim()) params.set(key, value.trim());
  }
  return apiRequest<{ volumes: VolumeSummary[] }>(`${storage}/volumes${params.size ? "?" + params : ""}`, { signal });
}

export function fetchVolumeProfile(node: string, volume: string) {
  return apiRequest<VolumeProfile>(`${nodeStorage(node)}/volumes/${encodeURIComponent(volume)}?lookback_days=7`);
}
