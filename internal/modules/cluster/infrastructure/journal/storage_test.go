package journal

//go:generate go run -mod=mod go.uber.org/mock/mockgen -destination=storage_client_mock_test.go -package=journal github.com/swarm-deploy/node-journal/pkg/grpc-api/nodejournal/metrics/v1 StorageProfileServiceClient

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metricsv1 "github.com/swarm-deploy/node-journal/pkg/grpc-api/nodejournal/metrics/v1"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestStorageSnapshotsAndVolumeMeasurements(t *testing.T) {
	reader := NewMockStorageProfileServiceClient(gomock.NewController(t))
	c := &Client{storage: reader}
	collected := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	measured := collected.Add(-12 * time.Hour)
	inventory := &metricsv1.SnapshotState{CollectedAt: timestamppb.New(collected)}
	fs := &metricsv1.SnapshotState{CollectedAt: timestamppb.New(collected.Add(-time.Hour)), Stale: true}
	reader.EXPECT().GetClusterStorageOverview(gomock.Any(), gomock.Any()).Return(
		&metricsv1.GetClusterStorageOverviewResponse{
			Nodes: []*metricsv1.NodeStorageBrief{{NodeId: "a", FilesystemsState: fs, CapacityIncomplete: true}},
		}, nil)
	overview, err := c.GetClusterStorageOverview(t.Context())
	require.NoError(t, err)
	require.Len(t, overview.Nodes, 1)
	assert.True(t, overview.Nodes[0].CapacityIncomplete)
	assert.True(t, overview.Nodes[0].FilesystemsState.Stale)
	assert.Nil(t, overview.Nodes[0].VolumesState)

	reader.EXPECT().GetNodeStorageDetail(gomock.Any(), &metricsv1.GetNodeStorageDetailRequest{NodeId: "a"}).Return(
		&metricsv1.GetNodeStorageDetailResponse{
			NodeId: "a", FilesystemsState: fs, VolumesState: inventory,
			Filesystems: []*metricsv1.NodeFilesystemProfile{{
				Current:                    &metricsv1.NodeFilesystemSnapshot{Device: "/dev/sda", MountPoint: "/", ReadOnly: true},
				BreakdownUnavailableReason: "stale_filesystems",
			}},
			Volumes: []*metricsv1.VolumeSummary{
				{NodeId: "a", VolumeName: "empty", SizingStatus: metricsv1.VolumeSizingStatus_VOLUME_SIZING_STATUS_TIMEOUT,
					SizeBytes: new(uint64), InodeCount: new(uint64), SizedAt: timestamppb.New(measured), VolumesState: inventory},
				{NodeId: "a", VolumeName: "pending", SizingStatus: metricsv1.VolumeSizingStatus_VOLUME_SIZING_STATUS_PENDING,
					SizeBytes: new(uint64), VolumesState: inventory},
			},
		}, nil)
	detail, err := c.GetNodeStorageDetail(t.Context(), "a")
	require.NoError(t, err)
	assert.Equal(t, collected, detail.VolumesState.CollectedAt)
	assert.False(t, detail.VolumesState.Stale)
	assert.True(t, detail.FilesystemsState.Stale)
	require.Len(t, detail.Filesystems, 1)
	assert.True(t, detail.Filesystems[0].Current.ReadOnly)
	assert.Nil(t, detail.Filesystems[0].VolumesBytes)
	require.Len(t, detail.Volumes, 2)
	assert.Equal(t, "TIMEOUT", detail.Volumes[0].SizingStatus)
	assert.Equal(t, &measured, detail.Volumes[0].SizedAt)
	assert.Equal(t, new(uint64), detail.Volumes[0].SizeBytes)
	assert.Nil(t, detail.Volumes[1].SizeBytes)
	assert.Nil(t, detail.Volumes[1].SizedAt)
}

func TestStorageVolumeQueryAndProfile(t *testing.T) {
	reader := NewMockStorageProfileServiceClient(gomock.NewController(t))
	c := &Client{storage: reader}
	volume := &metricsv1.VolumeSummary{
		NodeId: "b", VolumeName: "data", Status: metricsv1.VolumeStatus_VOLUME_STATUS_IN_USE,
		Attachments: []*metricsv1.VolumeAttachment{
			{ContainerId: "c", Kind: metricsv1.ContainerKind_SWARM_TASK, Destination: "/one", Rw: true},
			{ContainerId: "c", Kind: metricsv1.ContainerKind_SWARM_TASK, Destination: "/two"},
		},
	}
	reader.EXPECT().ListClusterVolumes(gomock.Any(), &metricsv1.ListClusterVolumesRequest{
		NodeId: "b", StackName: "prod", ServiceName: "prod_api", Status: metricsv1.VolumeStatus_VOLUME_STATUS_IN_USE, Limit: 1,
	}).Return(&metricsv1.ListClusterVolumesResponse{Volumes: []*metricsv1.VolumeSummary{volume}}, nil)
	list, err := c.ListClusterVolumes(t.Context(), domain.VolumeQuery{
		NodeID: "b", StackName: "prod", ServiceName: "prod_api", Status: "IN_USE", Limit: 1,
	})
	require.NoError(t, err)
	require.Len(t, list.Volumes, 1)
	assert.Equal(t, "IN_USE", list.Volumes[0].Status)
	require.Len(t, list.Volumes[0].Attachments, 2)
	assert.Equal(t, "SWARM_TASK", list.Volumes[0].Attachments[0].Kind)
	assert.True(t, list.Volumes[0].Attachments[0].RW)
	assert.Equal(t, "/two", list.Volumes[0].Attachments[1].Destination)

	reader.EXPECT().GetVolumeProfile(gomock.Any(), &metricsv1.GetVolumeProfileRequest{
		NodeId: "b", VolumeName: "data", LookbackDays: 90,
	}).Return(&metricsv1.GetVolumeProfileResponse{Summary: volume, Timeline: []*metricsv1.StorageTimelinePoint{
		{Timestamp: timestamppb.New(time.Unix(100, 0)), SizeBytes: 123},
	}}, nil)
	profile, err := c.GetVolumeProfile(t.Context(), "b", "data", 90)
	require.NoError(t, err)
	require.Len(t, profile.Timeline, 1)
	assert.Equal(t, uint64(123), profile.Timeline[0].SizeBytes)
	assert.Nil(t, profile.ParentFilesystem)
}

func TestStorageGRPCErrors(t *testing.T) {
	reader := NewMockStorageProfileServiceClient(gomock.NewController(t))
	c := &Client{storage: reader}
	for _, code := range []codes.Code{codes.Unimplemented, codes.Unavailable} {
		reader.EXPECT().GetClusterStorageOverview(gomock.Any(), gomock.Any()).Return(nil, status.Error(code, "unavailable"))
		_, err := c.GetClusterStorageOverview(t.Context())
		assert.ErrorIs(t, err, domain.ErrJournalUnavailable)
	}
	reader.EXPECT().GetVolumeProfile(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "missing"))
	_, err := c.GetVolumeProfile(t.Context(), "a", "data", 7)
	assert.ErrorIs(t, err, domain.ErrVolumeNotFound)
	_, err = c.ListClusterVolumes(t.Context(), domain.VolumeQuery{Status: "bad"})
	assert.ErrorIs(t, err, domain.ErrJournalQueryInvalid)
}
