package domain

import (
	"context"
	"errors"
	"time"
)

// ErrVolumeNotFound indicates that the journal has no current instance on the requested node.
var ErrVolumeNotFound = errors.New("volume observation not found")

//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=storage.go -destination=journalmock/mock_storage.go -package=journalmock

// StorageReader reads the optional storage profiles over the Node Journal connection.
type StorageReader interface {
	// GetClusterStorageOverview reads totals and the latest independent node snapshots.
	GetClusterStorageOverview(context.Context) (ClusterStorageOverview, error)
	// GetNodeStorageDetail reads the last known inventory and filesystems for a node.
	GetNodeStorageDetail(context.Context, string) (NodeStorageDetail, error)
	// ListClusterVolumes applies filters and the limit in the journal.
	ListClusterVolumes(context.Context, VolumeQuery) (ClusterVolumes, error)
	// GetVolumeProfile reads the current instance on one node and its history.
	GetVolumeProfile(context.Context, string, string, uint32) (VolumeProfile, error)
}

// VolumeQuery selects observed attachments and volumes. Zero limit returns all matches.
type VolumeQuery struct {
	// NodeID restricts the inventory to a single Swarm node.
	NodeID string
	// StackName matches the stack or project of an attachment.
	StackName string
	// ServiceName matches the service of the same attachment.
	ServiceName string
	// Status selects the observed attachment state.
	Status string
	// Limit caps the sorted results after filtering.
	Limit uint32
}

type ClusterStorageOverview struct {
	// TotalDiskBytes is the reported capacity in bytes.
	TotalDiskBytes uint64 `json:"total_disk_bytes"`
	// UsedDiskBytes used space from fresh filesystem snapshots.
	UsedDiskBytes uint64 `json:"used_disk_bytes"`
	// AvailableDiskBytes space available to unprivileged users on fresh filesystems.
	AvailableDiskBytes uint64 `json:"available_disk_bytes"`
	// TotalVolumesBytes sum of known volume sizes from fresh inventories.
	TotalVolumesBytes uint64 `json:"total_volumes_bytes"`
	// UnusedBytes known size of volumes without container attachments.
	UnusedBytes uint64 `json:"unused_bytes"`
	// TotalVolumesCount number of volumes in fresh inventories.
	TotalVolumesCount uint32 `json:"total_volumes_count"`
	// UnusedVolumesCount number of volumes without attachments.
	UnusedVolumesCount uint32 `json:"unused_volumes_count"`
	// Nodes node observations, including nodes with just one kind of snapshot.
	Nodes []NodeStorageBrief `json:"nodes"`
	// MeasuredVolumesCount number of volumes with a successful measurement.
	MeasuredVolumesCount uint32 `json:"measured_volumes_count"`
	// MeasuredUnusedVolumesCount number of measured volumes without attachments.
	MeasuredUnusedVolumesCount uint32 `json:"measured_unused_volumes_count"`
}

type NodeStorageDetail struct {
	// NodeID identifies the Swarm node ID.
	NodeID string `json:"node_id"`
	// Filesystems last observed filesystems on the node.
	Filesystems []NodeFilesystemProfile `json:"filesystems"`
	// Volumes observed local volumes in journal order.
	Volumes []VolumeSummary `json:"volumes"`
	// FilesystemsState last complete filesystem snapshot, if any.
	FilesystemsState *SnapshotState `json:"filesystems_state,omitempty"`
	// VolumesState last complete volume inventory, if any.
	VolumesState *SnapshotState `json:"volumes_state,omitempty"`
}

type ClusterVolumes struct {
	// Volumes observed local volumes in journal order.
	Volumes []VolumeSummary `json:"volumes"`
}

type VolumeProfile struct {
	// Summary current observation of this volume instance.
	Summary VolumeSummary `json:"summary"`
	// ParentFilesystem confirmed parent filesystem, if available.
	ParentFilesystem *NodeFilesystemProfile `json:"parent_filesystem,omitempty"`
	// Timeline history of this volume instance in chronological order.
	Timeline []StorageTimelinePoint `json:"timeline"`
	// FilesystemsState last complete filesystem snapshot, if any.
	FilesystemsState *SnapshotState `json:"filesystems_state,omitempty"`
}

type NodeStorageBrief struct {
	// NodeID identifies the Swarm node ID.
	NodeID string `json:"node_id"`
	// TotalDiskBytes is the reported capacity in bytes.
	TotalDiskBytes uint64 `json:"total_disk_bytes"`
	// AvailableDiskBytes space available to unprivileged users on fresh filesystems.
	AvailableDiskBytes uint64 `json:"available_disk_bytes"`
	// MaxFSUsagePercent highest filesystem utilization on the node.
	MaxFSUsagePercent *float64 `json:"max_fs_usage_percent,omitempty"`
	// MinDaysToFull earliest predicted exhaustion of available space.
	MinDaysToFull *float64 `json:"min_days_to_full,omitempty"`
	// UnusedBytes known size of volumes without container attachments.
	UnusedBytes uint64 `json:"unused_bytes"`
	// CapacityIncomplete indicates that shared filesystem capacity was excluded from the totals.
	CapacityIncomplete bool `json:"capacity_incomplete"`
	// HasReadOnlyFS whether any filesystem is read-only.
	HasReadOnlyFS bool `json:"has_read_only_fs"`
	// FilesystemsState last complete filesystem snapshot, if any.
	FilesystemsState *SnapshotState `json:"filesystems_state,omitempty"`
	// VolumesState last complete volume inventory, if any.
	VolumesState *SnapshotState `json:"volumes_state,omitempty"`
}

type NodeFilesystemProfile struct {
	// Current last observed filesystem counters.
	Current NodeFilesystemSnapshot `json:"current"`
	// UsagePercent used fraction of capacity as a percentage.
	UsagePercent *float64 `json:"usage_percent,omitempty"`
	// InodeUsagePercent used fraction of available inodes as a percentage.
	InodeUsagePercent *float64 `json:"inode_usage_percent,omitempty"`
	// VolumesBytes estimated bytes attributed to local volumes.
	VolumesBytes *uint64 `json:"volumes_bytes,omitempty"`
	// UnattributedBytes estimated remaining used bytes when the breakdown is consistent.
	UnattributedBytes *uint64 `json:"unattributed_bytes,omitempty"`
	// GrowthBytesPerDay7D seven-day trend in bytes per day.
	GrowthBytesPerDay7D *float64 `json:"growth_bytes_per_day_7d,omitempty"`
	// DaysToFull predicted days until available space runs out.
	DaysToFull *float64 `json:"days_to_full,omitempty"`
	// BreakdownUnavailableReason reason for omitting the filesystem breakdown, empty when available.
	BreakdownUnavailableReason string `json:"breakdown_unavailable_reason"`
}

type NodeFilesystemSnapshot struct {
	// Device filesystem source on this node.
	Device string `json:"device"`
	// MountPoint representative mount path on the host.
	MountPoint string `json:"mount_point"`
	// FSType filesystem type.
	FSType string `json:"fs_type"`
	// TotalBytes filesystem capacity.
	TotalBytes uint64 `json:"total_bytes"`
	// UsedBytes allocated bytes.
	UsedBytes uint64 `json:"used_bytes"`
	// AvailableBytes bytes available to unprivileged users.
	AvailableBytes uint64 `json:"available_bytes"`
	// InodesTotal total inodes.
	InodesTotal uint64 `json:"inodes_total"`
	// InodesUsed allocated inodes.
	InodesUsed uint64 `json:"inodes_used"`
	// InodesFree remaining inodes.
	InodesFree uint64 `json:"inodes_free"`
	// ReadOnly read-only status on the host.
	ReadOnly bool `json:"read_only"`
}

type VolumeAttachment struct {
	// ContainerID docker container ID.
	ContainerID string `json:"container_id"`
	// ContainerName docker container name.
	ContainerName string `json:"container_name"`
	// Kind container origin.
	Kind string `json:"kind"`
	// StackName stack or Compose project name when known.
	StackName string `json:"stack_name"`
	// ServiceName full service name when known.
	ServiceName string `json:"service_name"`
	// Destination path inside the container.
	Destination string `json:"destination"`
	// RW whether the attachment allows writes.
	RW bool `json:"rw"`
	// ContainerRunning whether the container was running during inventory.
	ContainerRunning bool `json:"container_running"`
}

type VolumeSummary struct {
	// NodeID identifies the Swarm node ID.
	NodeID string `json:"node_id"`
	// VolumeName docker volume name scoped to the node.
	VolumeName string `json:"volume_name"`
	// Driver docker volume driver.
	Driver string `json:"driver"`
	// FSMountPoint parent filesystem mount path, if confirmed.
	FSMountPoint *string `json:"fs_mount_point,omitempty"`
	// Status attachment status at the last inventory.
	Status string `json:"status"`
	// SizingStatus outcome of the latest sizing attempt.
	SizingStatus string `json:"sizing_status"`
	// SizeBytes allocated bytes at the last successful measurement.
	SizeBytes *uint64 `json:"size_bytes,omitempty"`
	// InodeCount unique inodes at the last successful measurement.
	InodeCount *uint64 `json:"inode_count,omitempty"`
	// GrowthBytesPerDay7D seven-day trend in bytes per day.
	GrowthBytesPerDay7D *float64 `json:"growth_bytes_per_day_7d,omitempty"`
	// Attachments observed container mounts, one per destination.
	Attachments []VolumeAttachment `json:"attachments"`
	// SizedAt time of the last successful measurement.
	SizedAt *time.Time `json:"sized_at,omitempty"`
	// VolumesState last complete volume inventory, if any.
	VolumesState *SnapshotState `json:"volumes_state,omitempty"`
	// CreatedAt docker creation time, when known.
	CreatedAt *time.Time `json:"created_at,omitempty"`
}

type StorageTimelinePoint struct {
	// Timestamp start of the history bucket.
	Timestamp time.Time `json:"timestamp"`
	// SizeBytes allocated bytes at the last successful measurement.
	SizeBytes uint64 `json:"size_bytes"`
	// InodeCount unique inodes at the last successful measurement.
	InodeCount uint64 `json:"inode_count"`
}

type SnapshotState struct {
	// CollectedAt time of the most recent full snapshot.
	CollectedAt time.Time `json:"collected_at"`
	// Stale whether the snapshot is beyond the freshness window.
	Stale bool `json:"stale"`
}
