package usecase

import (
	"errors"
	"testing"
	"time"

	"github.com/docker/docker/api/types/mount"
	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain/journalmock"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestStorageOverviewIndependentCoverage(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockStorageReader(ctrl)
	nodes := swarm.NewMockNodeManager(ctrl)
	fresh := &domain.SnapshotState{CollectedAt: time.Unix(100, 0)}
	old := &domain.SnapshotState{CollectedAt: time.Unix(50, 0), Stale: true}
	reader.EXPECT().GetClusterStorageOverview(gomock.Any()).Return(domain.ClusterStorageOverview{
		TotalDiskBytes: 123, TotalVolumesCount: 2,
		Nodes: []domain.NodeStorageBrief{
			{NodeID: "a", FilesystemsState: fresh, VolumesState: old, CapacityIncomplete: true},
			{NodeID: "b", VolumesState: fresh},
			{NodeID: "gone", FilesystemsState: fresh},
		},
	}, nil)
	nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{{ID: "c", Hostname: "empty"}, {ID: "b"}, {ID: "a"}}, nil)
	overview, err := NewStorage(reader, nodes, swarm.NewMockServiceManager(ctrl)).GetClusterStorageOverview(t.Context())
	require.NoError(t, err)
	assert.Equal(t, uint32(3), overview.ExpectedNodes)
	assert.Equal(t, uint32(1), overview.FreshFilesystemsNodes)
	assert.Equal(t, uint32(1), overview.FreshVolumesNodes)
	assert.Equal(t, uint64(123), overview.TotalDiskBytes)
	require.Len(t, overview.Nodes, 4)
	assert.True(t, overview.Nodes[0].CapacityIncomplete)
	assert.Nil(t, overview.Nodes[1].FilesystemsState)
	assert.Equal(t, "empty", overview.Nodes[2].Hostname)
	assert.True(t, overview.Nodes[2].Expected)
	assert.Nil(t, overview.Nodes[2].VolumesState)
	assert.False(t, overview.Nodes[3].Expected)
}

func TestStorageVolumePlacement(t *testing.T) {
	for _, tc := range []struct {
		name        string
		constraints []string
		stale       bool
		want        string
		matches     []string
	}{
		{"node id", []string{"node.id==a"}, false, "match", []string{"a"}},
		{"same name elsewhere", []string{"node.id==b"}, false, "mismatch", []string{"b"}},
		{"shared label", []string{"node.labels.disk==ssd"}, false, "multiple", []string{"a", "b"}},
		{"combined", []string{"node.labels.disk==ssd", "node.role==manager"}, false, "match", []string{"a"}},
		{"no matching node", []string{"node.labels.disk==ssd", "node.id==c"}, false, "none", []string{}},
		{"invalid constraints", []string{"broken"}, false, "unknown", []string{}},
		{"stale observation", []string{"node.id==a"}, true, "unknown", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			reader := journalmock.NewMockStorageReader(ctrl)
			nodes := swarm.NewMockNodeManager(ctrl)
			services := swarm.NewMockServiceManager(ctrl)
			reader.EXPECT().GetVolumeProfile(gomock.Any(), "a", "data", uint32(7)).Return(domain.VolumeProfile{
				Summary: domain.VolumeSummary{NodeID: "a", VolumeName: "data", Driver: "local", Status: "UNUSED",
					VolumesState: &domain.SnapshotState{CollectedAt: time.Unix(100, 0), Stale: tc.stale},
					Attachments:  []domain.VolumeAttachment{},
				},
			}, nil)
			nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{
				{ID: "b", Role: "worker", Labels: map[string]string{"disk": "ssd"}},
				{ID: "a", Role: "manager", Labels: map[string]string{"disk": "ssd"}},
			}, nil)
			services.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return([]swarm.StackService{{
				FullName: "prod_db", Stack: "prod", Replicas: new(uint64),
				ServiceSpec: dockerswarm.ServiceSpec{TaskTemplate: dockerswarm.TaskSpec{
					Placement: &dockerswarm.Placement{Constraints: tc.constraints},
					ContainerSpec: &dockerswarm.ContainerSpec{Mounts: []mount.Mount{
						{Type: mount.TypeVolume, Source: "data", Target: "/db"},
						{Type: mount.TypeVolume, Source: "data", Target: "/other"},
					}},
				}},
			}}, nil)
			p, err := NewStorage(reader, nodes, services).GetVolumeProfile(t.Context(), "a", "data", 7)
			require.NoError(t, err)
			assert.Empty(t, p.Summary.Attachments)
			require.Len(t, p.Summary.References, 1)
			assert.Equal(t, "prod_db", p.Summary.References[0].ServiceName)
			assert.Equal(t, tc.want, p.Summary.References[0].Placement)
			assert.Equal(t, tc.matches, p.Summary.References[0].MatchingNodeIDs)
		})
	}
}

func TestStorageServiceInventoryUnavailable(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockStorageReader(ctrl)
	services := swarm.NewMockServiceManager(ctrl)
	reader.EXPECT().ListClusterVolumes(gomock.Any(), domain.VolumeQuery{}).Return(domain.ClusterVolumes{
		Volumes: []domain.VolumeSummary{{NodeID: "a", VolumeName: "data", Status: "UNUSED"}},
	}, nil)
	services.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return(nil, errors.New("unavailable"))
	result, err := NewStorage(reader, swarm.NewMockNodeManager(ctrl), services).ListClusterVolumes(t.Context(), domain.VolumeQuery{})
	require.NoError(t, err)
	require.Len(t, result.Volumes, 1)
	assert.False(t, result.Volumes[0].ReferencesAvailable)
	assert.Empty(t, result.Volumes[0].References)
}
