package journal

import (
	"context"
	"fmt"
	"strings"

	metricsv1 "github.com/swarm-deploy/node-journal/pkg/grpc-api/nodejournal/metrics/v1"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var _ domain.StorageReader = (*Client)(nil)

// GetClusterStorageOverview reads journal totals without recomputing them from partial snapshots.
func (c *Client) GetClusterStorageOverview(ctx context.Context) (domain.ClusterStorageOverview, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	p, err := c.storage.GetClusterStorageOverview(ctx, &metricsv1.GetClusterStorageOverviewRequest{})
	if err != nil {
		return domain.ClusterStorageOverview{}, storageError(err)
	}
	result := domain.ClusterStorageOverview{
		TotalDiskBytes: p.TotalDiskBytes, UsedDiskBytes: p.UsedDiskBytes, AvailableDiskBytes: p.AvailableDiskBytes,
		TotalVolumesBytes: p.TotalVolumesBytes, UnusedBytes: p.UnusedBytes, TotalVolumesCount: p.TotalVolumesCount,
		UnusedVolumesCount: p.UnusedVolumesCount, MeasuredVolumesCount: p.MeasuredVolumesCount,
		MeasuredUnusedVolumesCount: p.MeasuredUnusedVolumesCount,
		Nodes:                      make([]domain.NodeStorageBrief, 0, len(p.Nodes)),
	}
	for _, n := range p.Nodes {
		result.Nodes = append(result.Nodes, domain.NodeStorageBrief{
			NodeID: n.NodeId, TotalDiskBytes: n.TotalDiskBytes, AvailableDiskBytes: n.AvailableDiskBytes,
			MaxFSUsagePercent: n.MaxFsUsagePercent, MinDaysToFull: n.MinDaysToFull,
			UnusedBytes: n.UnusedBytes, HasReadOnlyFS: n.HasReadOnlyFs, CapacityIncomplete: n.CapacityIncomplete,
			FilesystemsState: snapshotState(n.FilesystemsState), VolumesState: snapshotState(n.VolumesState),
		})
	}
	return result, nil
}

// GetNodeStorageDetail reads the two independent snapshots, including stale observations.
func (c *Client) GetNodeStorageDetail(ctx context.Context, nodeID string) (domain.NodeStorageDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	p, err := c.storage.GetNodeStorageDetail(ctx, &metricsv1.GetNodeStorageDetailRequest{NodeId: nodeID})
	if err != nil {
		return domain.NodeStorageDetail{}, storageError(err)
	}
	result := domain.NodeStorageDetail{
		NodeID: p.NodeId, FilesystemsState: snapshotState(p.FilesystemsState),
		VolumesState: snapshotState(p.VolumesState), Volumes: volumeSummaries(p.Volumes),
		Filesystems: make([]domain.NodeFilesystemProfile, 0, len(p.Filesystems)),
	}
	for _, fs := range p.Filesystems {
		result.Filesystems = append(result.Filesystems, filesystemProfile(fs))
	}
	return result, nil
}

// ListClusterVolumes delegates attachment filtering, ordering and limiting to the journal.
func (c *Client) ListClusterVolumes(ctx context.Context, q domain.VolumeQuery) (domain.ClusterVolumes, error) {
	var state metricsv1.VolumeStatus
	if q.Status != "" {
		value, ok := metricsv1.VolumeStatus_value["VOLUME_STATUS_"+q.Status]
		if !ok || value == 0 {
			return domain.ClusterVolumes{}, fmt.Errorf("%w: invalid volume status", domain.ErrJournalQueryInvalid)
		}
		state = metricsv1.VolumeStatus(value)
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	p, err := c.storage.ListClusterVolumes(ctx, &metricsv1.ListClusterVolumesRequest{
		NodeId: q.NodeID, StackName: q.StackName, ServiceName: q.ServiceName, Status: state, Limit: q.Limit,
	})
	if err != nil {
		return domain.ClusterVolumes{}, storageError(err)
	}
	return domain.ClusterVolumes{Volumes: volumeSummaries(p.Volumes)}, nil
}

// GetVolumeProfile scopes history to the current volume instance on the requested node.
func (c *Client) GetVolumeProfile(
	ctx context.Context, nodeID, name string, days uint32,
) (domain.VolumeProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	p, err := c.storage.GetVolumeProfile(ctx, &metricsv1.GetVolumeProfileRequest{
		NodeId: nodeID, VolumeName: name, LookbackDays: days,
	})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return domain.VolumeProfile{}, domain.ErrVolumeNotFound
		}
		return domain.VolumeProfile{}, storageError(err)
	}
	if p.Summary == nil || p.Summary.NodeId != nodeID || p.Summary.VolumeName != name {
		return domain.VolumeProfile{}, fmt.Errorf("%w: invalid volume profile", domain.ErrJournalUnavailable)
	}
	result := domain.VolumeProfile{
		Summary: volumeSummary(p.Summary), FilesystemsState: snapshotState(p.FilesystemsState),
		Timeline: make([]domain.StorageTimelinePoint, 0, len(p.Timeline)),
	}
	if p.ParentFilesystem != nil {
		parent := filesystemProfile(p.ParentFilesystem)
		result.ParentFilesystem = &parent
	}
	for _, point := range p.Timeline {
		at := observationTime(point.Timestamp)
		if at == nil {
			return domain.VolumeProfile{}, fmt.Errorf("%w: invalid volume history timestamp", domain.ErrJournalUnavailable)
		}
		result.Timeline = append(result.Timeline, domain.StorageTimelinePoint{
			Timestamp: *at, SizeBytes: point.SizeBytes, InodeCount: point.InodeCount,
		})
	}
	return result, nil
}

func storageError(err error) error {
	if status.Code(err) == codes.Unimplemented {
		return fmt.Errorf("%w: node journal does not support storage profiles", domain.ErrJournalUnavailable)
	}
	return mapError(err)
}

func snapshotState(p *metricsv1.SnapshotState) *domain.SnapshotState {
	at := observationTime(p.GetCollectedAt())
	if at == nil {
		return nil
	}
	return &domain.SnapshotState{CollectedAt: *at, Stale: p.Stale}
}

func filesystemProfile(p *metricsv1.NodeFilesystemProfile) domain.NodeFilesystemProfile {
	fs := p.GetCurrent()
	return domain.NodeFilesystemProfile{
		Current: domain.NodeFilesystemSnapshot{
			Device: fs.GetDevice(), MountPoint: fs.GetMountPoint(), FSType: fs.GetFsType(),
			TotalBytes: fs.GetTotalBytes(), UsedBytes: fs.GetUsedBytes(), AvailableBytes: fs.GetAvailableBytes(),
			InodesTotal: fs.GetInodesTotal(), InodesUsed: fs.GetInodesUsed(), InodesFree: fs.GetInodesFree(),
			ReadOnly: fs.GetReadOnly(),
		},
		UsagePercent: p.UsagePercent, InodeUsagePercent: p.InodeUsagePercent, VolumesBytes: p.VolumesBytes,
		UnattributedBytes: p.UnattributedBytes, GrowthBytesPerDay7D: p.GrowthBytesPerDay_7D,
		DaysToFull: p.DaysToFull, BreakdownUnavailableReason: p.BreakdownUnavailableReason,
	}
}

func volumeSummaries(volumes []*metricsv1.VolumeSummary) []domain.VolumeSummary {
	result := make([]domain.VolumeSummary, 0, len(volumes))
	for _, volume := range volumes {
		result = append(result, volumeSummary(volume))
	}
	return result
}

func volumeSummary(p *metricsv1.VolumeSummary) domain.VolumeSummary {
	result := domain.VolumeSummary{
		NodeID: p.NodeId, VolumeName: p.VolumeName, Driver: p.Driver, FSMountPoint: p.FsMountPoint,
		Status:       strings.TrimPrefix(p.Status.String(), "VOLUME_STATUS_"),
		SizingStatus: strings.TrimPrefix(p.SizingStatus.String(), "VOLUME_SIZING_STATUS_"),
		CreatedAt:    observationTime(p.CreatedAt), SizedAt: observationTime(p.SizedAt),
		VolumesState: snapshotState(p.VolumesState),
		Attachments:  make([]domain.VolumeAttachment, 0, len(p.Attachments)),
	}
	if result.SizedAt != nil {
		result.SizeBytes = p.SizeBytes
		result.InodeCount = p.InodeCount
		result.GrowthBytesPerDay7D = p.GrowthBytesPerDay_7D
	}
	for _, a := range p.Attachments {
		result.Attachments = append(result.Attachments, domain.VolumeAttachment{
			ContainerID: a.ContainerId, ContainerName: a.ContainerName,
			Kind:      strings.TrimPrefix(a.Kind.String(), "CONTAINER_KIND_"),
			StackName: a.StackName, ServiceName: a.ServiceName, Destination: a.Destination,
			RW: a.Rw, ContainerRunning: a.ContainerRunning,
		})
	}
	return result
}
