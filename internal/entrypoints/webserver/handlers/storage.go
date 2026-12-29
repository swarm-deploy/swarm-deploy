package handlers

import (
	"context"
	"errors"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
)

// GetClusterStorageOverview returns the observed totals and independent coverage counts.
func (h *handler) GetClusterStorageOverview(ctx context.Context) (generated.GetClusterStorageOverviewRes, error) {
	if h.storageProfiles == nil {
		return nil, storageDisabledError()
	}
	p, err := h.storageProfiles.GetClusterStorageOverview(ctx)
	if err != nil {
		return nil, storageHTTPError(err)
	}
	result := &generated.ClusterStorageOverview{
		TotalDiskBytes: p.TotalDiskBytes, UsedDiskBytes: p.UsedDiskBytes, AvailableDiskBytes: p.AvailableDiskBytes,
		TotalVolumesBytes: p.TotalVolumesBytes, UnusedBytes: p.UnusedBytes, TotalVolumesCount: p.TotalVolumesCount,
		UnusedVolumesCount: p.UnusedVolumesCount, MeasuredVolumesCount: p.MeasuredVolumesCount,
		MeasuredUnusedVolumesCount: p.MeasuredUnusedVolumesCount, ExpectedNodes: p.ExpectedNodes,
		FreshFilesystemsNodes: p.FreshFilesystemsNodes, FreshVolumesNodes: p.FreshVolumesNodes,
		Nodes: make([]generated.NodeStorageBrief, 0, len(p.Nodes)),
	}
	for _, n := range p.Nodes {
		brief := generated.NodeStorageBrief{
			NodeID: n.NodeID, Hostname: n.Hostname, Expected: n.Expected, CapacityIncomplete: n.CapacityIncomplete,
			TotalDiskBytes: n.TotalDiskBytes, AvailableDiskBytes: n.AvailableDiskBytes, UnusedBytes: n.UnusedBytes,
			HasReadOnlyFs: n.HasReadOnlyFS, FilesystemsState: storageSnapshot(n.FilesystemsState),
			VolumesState: storageSnapshot(n.VolumesState),
		}
		if n.MaxFSUsagePercent != nil {
			brief.MaxFsUsagePercent.SetTo(*n.MaxFSUsagePercent)
		}
		if n.MinDaysToFull != nil {
			brief.MinDaysToFull.SetTo(*n.MinDaysToFull)
		}
		result.Nodes = append(result.Nodes, brief)
	}
	return result, nil
}

// GetNodeStorageDetail returns the last known snapshots for the requested node.
func (h *handler) GetNodeStorageDetail(
	ctx context.Context, params generated.GetNodeStorageDetailParams,
) (generated.GetNodeStorageDetailRes, error) {
	if h.storageProfiles == nil {
		return nil, storageDisabledError()
	}
	p, err := h.storageProfiles.GetNodeStorageDetail(ctx, params.Node)
	if err != nil {
		return nil, storageHTTPError(err)
	}
	result := &generated.NodeStorageDetail{
		NodeID: p.NodeID, FilesystemsState: storageSnapshot(p.FilesystemsState),
		VolumesState: storageSnapshot(p.VolumesState), Volumes: storageVolumes(p.Volumes),
		Filesystems: make([]generated.NodeFilesystemProfile, 0, len(p.Filesystems)),
	}
	for _, fs := range p.Filesystems {
		result.Filesystems = append(result.Filesystems, storageFilesystem(fs))
	}
	return result, nil
}

// ListClusterVolumes returns the journal's filtered, ordered local volume inventory.
func (h *handler) ListClusterVolumes(
	ctx context.Context, params generated.ListClusterVolumesParams,
) (generated.ListClusterVolumesRes, error) {
	if h.storageProfiles == nil {
		return nil, storageDisabledError()
	}
	p, err := h.storageProfiles.ListClusterVolumes(ctx, domain.VolumeQuery{
		NodeID: params.NodeID.Value, StackName: params.StackName.Value, ServiceName: params.ServiceName.Value,
		Status: string(params.Status.Value), Limit: params.Limit.Value,
	})
	if err != nil {
		return nil, storageHTTPError(err)
	}
	return &generated.ClusterVolumes{Volumes: storageVolumes(p.Volumes)}, nil
}

// GetVolumeProfile returns one current instance and its history, scoped to the node.
func (h *handler) GetVolumeProfile(
	ctx context.Context, params generated.GetVolumeProfileParams,
) (generated.GetVolumeProfileRes, error) {
	if h.storageProfiles == nil {
		return nil, storageDisabledError()
	}
	p, err := h.storageProfiles.GetVolumeProfile(ctx, params.Node, params.Volume, params.LookbackDays.Value)
	if err != nil {
		return nil, storageHTTPError(err)
	}
	result := &generated.VolumeProfile{
		Summary: storageVolume(p.Summary), FilesystemsState: storageSnapshot(p.FilesystemsState),
		Timeline: make([]generated.StorageTimelinePoint, 0, len(p.Timeline)),
	}
	if p.ParentFilesystem != nil {
		result.ParentFilesystem.SetTo(storageFilesystem(*p.ParentFilesystem))
	}
	for _, point := range p.Timeline {
		result.Timeline = append(result.Timeline, generated.StorageTimelinePoint(point))
	}
	return result, nil
}

func storageDisabledError() error {
	return withStatusError(http.StatusServiceUnavailable, "node_journal_disabled", "node journal is not configured", nil)
}

func storageHTTPError(err error) error {
	var docker *swarm.DockerUnavailableError
	switch {
	case errors.As(err, &docker):
		// A Docker timeout also matches context.DeadlineExceeded below.
		return err
	case errors.Is(err, domain.ErrVolumeNotFound):
		return withStatusError(http.StatusNotFound, "volume_not_found", "volume not found", err)
	case errors.Is(err, domain.ErrJournalUnavailable), errors.Is(err, context.DeadlineExceeded):
		return withStatusError(http.StatusServiceUnavailable, "node_journal_unavailable", "Node Journal is unavailable", err)
	case errors.Is(err, domain.ErrJournalQueryInvalid), errors.Is(err, domain.ErrJournalEventNotFound):
		return clusterJournalHTTPError(err)
	default:
		return err
	}
}

func storageSnapshot(state *domain.SnapshotState) generated.OptSnapshotState {
	if state == nil {
		return generated.OptSnapshotState{}
	}
	return generated.NewOptSnapshotState(generated.SnapshotState(*state))
}

func storageFilesystem(fs domain.NodeFilesystemProfile) generated.NodeFilesystemProfile {
	current := fs.Current
	result := generated.NodeFilesystemProfile{
		Current: generated.NodeFilesystemSnapshot{
			Device: current.Device, MountPoint: current.MountPoint, FsType: current.FSType,
			TotalBytes: current.TotalBytes, UsedBytes: current.UsedBytes, AvailableBytes: current.AvailableBytes,
			InodesTotal: current.InodesTotal, InodesUsed: current.InodesUsed, InodesFree: current.InodesFree,
			ReadOnly: current.ReadOnly,
		},
		BreakdownUnavailableReason: fs.BreakdownUnavailableReason,
	}
	if fs.UsagePercent != nil {
		result.UsagePercent.SetTo(*fs.UsagePercent)
	}
	if fs.InodeUsagePercent != nil {
		result.InodeUsagePercent.SetTo(*fs.InodeUsagePercent)
	}
	if fs.VolumesBytes != nil {
		result.VolumesBytes.SetTo(*fs.VolumesBytes)
	}
	if fs.UnattributedBytes != nil {
		result.UnattributedBytes.SetTo(*fs.UnattributedBytes)
	}
	if fs.GrowthBytesPerDay7D != nil {
		result.GrowthBytesPerDay7d.SetTo(*fs.GrowthBytesPerDay7D)
	}
	if fs.DaysToFull != nil {
		result.DaysToFull.SetTo(*fs.DaysToFull)
	}
	return result
}

func storageVolumes(volumes []usecase.VolumeSummary) []generated.VolumeSummary {
	result := make([]generated.VolumeSummary, 0, len(volumes))
	for _, volume := range volumes {
		result = append(result, storageVolume(volume))
	}
	return result
}

func storageVolume(v usecase.VolumeSummary) generated.VolumeSummary {
	result := generated.VolumeSummary{
		NodeID: v.NodeID, VolumeName: v.VolumeName, Driver: v.Driver,
		Status: generated.VolumeSummaryStatus(v.Status), SizingStatus: generated.VolumeSummarySizingStatus(v.SizingStatus),
		VolumesState: storageSnapshot(v.VolumesState), ReferencesAvailable: v.ReferencesAvailable,
		Attachments: make([]generated.VolumeAttachment, 0, len(v.Attachments)),
		References:  make([]generated.VolumeReference, 0, len(v.References)),
	}
	if v.FSMountPoint != nil {
		result.FsMountPoint.SetTo(*v.FSMountPoint)
	}
	if v.SizeBytes != nil {
		result.SizeBytes.SetTo(*v.SizeBytes)
	}
	if v.InodeCount != nil {
		result.InodeCount.SetTo(*v.InodeCount)
	}
	if v.GrowthBytesPerDay7D != nil {
		result.GrowthBytesPerDay7d.SetTo(*v.GrowthBytesPerDay7D)
	}
	if v.SizedAt != nil {
		result.SizedAt.SetTo(*v.SizedAt)
	}
	if v.CreatedAt != nil {
		result.CreatedAt.SetTo(*v.CreatedAt)
	}
	for _, a := range v.Attachments {
		result.Attachments = append(result.Attachments, generated.VolumeAttachment{
			ContainerID: a.ContainerID, ContainerName: a.ContainerName, Kind: generated.VolumeAttachmentKind(a.Kind),
			StackName: a.StackName, ServiceName: a.ServiceName, Destination: a.Destination,
			Rw: a.RW, ContainerRunning: a.ContainerRunning,
		})
	}
	for _, ref := range v.References {
		result.References = append(result.References, generated.VolumeReference{
			ServiceName: ref.ServiceName, StackName: ref.StackName,
			Placement: generated.VolumeReferencePlacement(ref.Placement), MatchingNodeIds: ref.MatchingNodeIDs,
		})
	}
	return result
}
