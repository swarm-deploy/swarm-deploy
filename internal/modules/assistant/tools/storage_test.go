package tools

import (
	"testing"
	"time"

	"github.com/docker/docker/api/types/mount"
	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain/journalmock"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"go.uber.org/mock/gomock"
)

func TestStorageTools(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockStorageReader(ctrl)
	services := swarm.NewMockServiceManager(ctrl)
	nodes := swarm.NewMockNodeManager(ctrl)
	executor := NewExecutor(Dependencies{
		Metrics: metrics.NopMCP{}, StorageProfiles: usecase.NewStorage(reader, nodes, services),
	})
	state := &domain.SnapshotState{CollectedAt: time.Unix(100, 0)}
	volume := domain.VolumeSummary{
		NodeID: "a", VolumeName: "data", Status: "UNUSED", Driver: "local", VolumesState: state,
		Attachments: []domain.VolumeAttachment{},
	}
	reader.EXPECT().GetClusterStorageOverview(gomock.Any()).Return(domain.ClusterStorageOverview{
		Nodes: []domain.NodeStorageBrief{{NodeID: "a", VolumesState: state, CapacityIncomplete: true}},
	}, nil)
	reader.EXPECT().GetNodeStorageDetail(gomock.Any(), "a").Return(domain.NodeStorageDetail{
		NodeID: "a", VolumesState: state, Volumes: []domain.VolumeSummary{volume},
	}, nil)
	reader.EXPECT().GetVolumeProfile(gomock.Any(), "a", "data", uint32(0)).Return(domain.VolumeProfile{
		Summary: volume, Timeline: []domain.StorageTimelinePoint{},
	}, nil)
	reader.EXPECT().ListClusterVolumes(gomock.Any(), domain.VolumeQuery{
		Status: "UNUSED", NodeID: "a", Limit: 26,
	}).Return(domain.ClusterVolumes{Volumes: []domain.VolumeSummary{volume}}, nil)
	services.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return([]swarm.StackService{{
		FullName: "prod_db", Stack: "prod", Replicas: new(uint64),
		ServiceSpec: dockerswarm.ServiceSpec{TaskTemplate: dockerswarm.TaskSpec{
			ContainerSpec: &dockerswarm.ContainerSpec{Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: "data", Target: "/db"}}},
		}},
	}}, nil).Times(3)
	nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{{ID: "a"}, {ID: "b"}}, nil).Times(4)
	for _, tc := range []struct {
		tool, payload string
		want          []string
	}{
		{"cluster_storage_overview_get", `{}`, []string{`"expected_nodes":2`, `"fresh_volumes_nodes":1`, `"capacity_incomplete":true`}},
		{"cluster_node_storage_get", `{"node_id":"a"}`, []string{`"total_volumes":1`, `"truncated":false`}},
		{"cluster_volume_profile_get", `{"node_id":"a","volume_name":"data"}`, []string{`"timeline":[]`, `"placement":"multiple"`, `"matching_node_ids":["a","b"]`}},
		{"cluster_unused_volume_list", `{"node_id":"a"}`, []string{`"attachments":[]`, `"service_name":"prod_db"`, `"references_available":true`, `"status":"UNUSED"`}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			assert.False(t, toolResultCanBeTraced(tc.tool))
			result, err := executor.Execute(t.Context(), routing.Request{ToolName: tc.tool, Payload: tc.payload})
			require.NoError(t, err)
			for _, want := range tc.want {
				assert.Contains(t, result, want)
			}
		})
	}
}

func TestStorageToolsRequireJournalAndVolumeIdentity(t *testing.T) {
	executor := NewExecutor(Dependencies{Metrics: metrics.NopMCP{}})
	req := routing.Request{ToolName: "cluster_volume_profile_get", Payload: `{"volume_name":"data"}`}
	_, err := executor.Execute(t.Context(), req)
	assert.ErrorContains(t, err, "unknown tool")
	ctrl := gomock.NewController(t)
	executor = NewExecutor(Dependencies{Metrics: metrics.NopMCP{}, StorageProfiles: usecase.NewStorage(
		journalmock.NewMockStorageReader(ctrl), swarm.NewMockNodeManager(ctrl), swarm.NewMockServiceManager(ctrl),
	)})
	_, err = executor.Execute(t.Context(), req)
	assert.ErrorContains(t, err, "node_id")
}

func TestStorageToolsAllowlist(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled []string
		want    []string
	}{
		{"unrelated", []string{"date"}, nil},
		{"partial", []string{"cluster_storage_overview_get"}, []string{"cluster_storage_overview_get"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			reader := journalmock.NewMockStorageReader(ctrl)
			nodes := swarm.NewMockNodeManager(ctrl)
			executor := NewExecutor(Dependencies{
				Spec:            config.Spec{Assistant: config.AssistantSpec{Tools: tc.enabled}},
				Metrics:         metrics.NopMCP{},
				StorageProfiles: usecase.NewStorage(reader, nodes, swarm.NewMockServiceManager(ctrl)),
			})
			var registered []string
			for _, def := range executor.Definitions() {
				if def.Category == "storage" {
					registered = append(registered, string(def.Name))
				}
			}
			assert.ElementsMatch(t, tc.want, registered)
			denied := []string{"cluster_node_storage_get", "cluster_volume_profile_get", "cluster_unused_volume_list"}
			if len(tc.want) == 0 {
				denied = append(denied, "cluster_storage_overview_get")
			} else {
				reader.EXPECT().GetClusterStorageOverview(gomock.Any()).Return(domain.ClusterStorageOverview{}, nil)
				nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{}, nil)
				_, err := executor.Execute(t.Context(), routing.Request{ToolName: tc.want[0], Payload: `{}`})
				require.NoError(t, err)
			}
			for _, name := range denied {
				_, _, err := executor.ExecuteWithUsage(t.Context(), routing.Request{ToolName: name, Payload: `{}`})
				assert.ErrorContains(t, err, "unknown tool", name)
			}
		})
	}
}
