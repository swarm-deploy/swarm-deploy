package usecase

import (
	"testing"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain/journalmock"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestPlacementHeadroom(t *testing.T) {
	nodes := []swarm.Node{
		{ID: "manager", Role: "manager", Status: "ready", Availability: "active", Labels: map[string]string{"region": "eu"}},
		{ID: "worker-eu", Role: "worker", Status: "ready", Availability: "active", Labels: map[string]string{"region": "eu"}},
		{ID: "worker-eu2", Role: "worker", Status: "ready", Availability: "active", Labels: map[string]string{"region": "eu"}},
		{ID: "worker-us", Role: "worker", Status: "ready", Availability: "active", Labels: map[string]string{"region": "us"}},
		{ID: "down", Role: "worker", Status: "down", Availability: "active", Labels: map[string]string{"region": "eu"}},
		{ID: "drain", Role: "worker", Status: "ready", Availability: "drain", Labels: map[string]string{"region": "eu"}},
		{ID: "pause", Role: "worker", Status: "ready", Availability: "pause", Labels: map[string]string{"region": "eu"}},
		{ID: "unobserved", Role: "worker", Status: "ready", Availability: "active", Labels: map[string]string{"region": "eu"}},
	}
	headroom := []domain.LiveNodeHeadroom{
		{NodeID: "manager", Headroom: domain.NodeHeadroom{FreeCPU: 5, FreeMemMB: 500}},
		{NodeID: "worker-eu", Headroom: domain.NodeHeadroom{FreeCPU: 1.25, FreeMemMB: 100}},
		{NodeID: "worker-eu2", Headroom: domain.NodeHeadroom{FreeCPU: 0, FreeMemMB: 400}},
		{NodeID: "worker-us", Headroom: domain.NodeHeadroom{FreeCPU: 2, FreeMemMB: 200}},
		{NodeID: "down", Headroom: domain.NodeHeadroom{FreeCPU: 99, FreeMemMB: 9999}},
		{NodeID: "drain", Headroom: domain.NodeHeadroom{FreeCPU: 99, FreeMemMB: 9999}},
		{NodeID: "pause", Headroom: domain.NodeHeadroom{FreeCPU: 99, FreeMemMB: 9999}},
		{NodeID: "removed", Headroom: domain.NodeHeadroom{FreeCPU: 99, FreeMemMB: 9999}},
	}
	for _, tc := range []struct {
		name        string
		constraints []string
		ids         []string
		summary     PlacementHeadroom
		invalid     bool
	}{
		{"role and label", []string{"node.role == worker", "node.labels.region == eu"}, []string{"worker-eu", "worker-eu2"}, PlacementHeadroom{2, 100, 400, 0, 1.25}, false},
		{"inequality", []string{"node.role != worker"}, []string{"manager"}, PlacementHeadroom{1, 500, 500, 5, 5}, false},
		{"no constraints", nil, []string{"manager", "worker-eu", "worker-eu2", "worker-us"}, PlacementHeadroom{4, 100, 500, 0, 5}, false},
		{"no match", []string{"node.labels.region == ap"}, []string{}, PlacementHeadroom{}, false},
		{"invalid", []string{"not a constraint"}, nil, PlacementHeadroom{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filtered, summary, err := placementHeadroom(headroom, nodes, tc.constraints)
			if tc.invalid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			ids := make([]string, 0, len(filtered))
			for _, node := range filtered {
				ids = append(ids, node.NodeID)
			}
			assert.Equal(t, tc.ids, ids)
			assert.Equal(t, tc.summary, summary)
		})
	}
}

func TestResourceProfilesEnrichesCatalogAndPlacement(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockResourceProfileReader(ctrl)
	services := swarm.NewMockServiceManager(ctrl)
	nodes := swarm.NewMockNodeManager(ctrl)
	catalog := servicestore.NewSQLStore(testutil.OpenSQLite(t))
	require.NoError(t, catalog.ReplaceStack(t.Context(), "prod", []servicedomain.Info{{Stack: "prod", Name: "api", Spec: swarm.ServiceSpec{
		LimitCPUNano: 1500000000, RequestedCPUNano: 500000000, LimitRAMBytes: 512 << 20, RequestedRAMBytes: 128 << 20, Replicas: 3, Mode: "replicated",
	}}}))
	services.EXPECT().Inspect(gomock.Any(), "prod_api").Return(dockerswarm.Service{Spec: dockerswarm.ServiceSpec{
		Annotations:  dockerswarm.Annotations{Name: "prod_api", Labels: map[string]string{labelsdict.StackNamespace: "prod"}},
		TaskTemplate: dockerswarm.TaskSpec{Placement: &dockerswarm.Placement{Constraints: []string{"node.role == worker"}}},
	}}, nil)
	reader.EXPECT().GetServiceResourceProfile(gomock.Any(), "prod_api", 24*time.Hour).Return(domain.ServiceResourceProfile{
		Usage:              domain.ResourceUsage{CPUP95: 0.75, MemP95MB: 256},
		Signals:            domain.ResourceSignals{MemTrend: "STABLE"},
		ObservedContainers: 3,
		NodesHeadroom: []domain.LiveNodeHeadroom{
			{NodeID: "manager", Headroom: domain.NodeHeadroom{FreeCPU: 10, FreeMemMB: 5120}},
			{NodeID: "worker", Headroom: domain.NodeHeadroom{FreeCPU: 1, FreeMemMB: 1024}},
		},
	}, nil)
	nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{
		{ID: "manager", Role: "manager", Status: "ready", Availability: "active"},
		{ID: "worker", Role: "worker", Status: "ready", Availability: "active"},
	}, nil)
	p, err := NewResourceProfiles(reader, catalog, services, nodes).GetServiceResourceProfile(t.Context(), "prod_api", 24*time.Hour)
	require.NoError(t, err)
	assert.Equal(t, ConfiguredResources{CPULimit: 1.5, CPUReservation: 0.5, MemLimitMB: 512, MemReservationMB: 128, Replicas: 3, Mode: "replicated"}, p.Configured)
	assert.Equal(t, 0.75, p.Usage.CPUP95)
	assert.Equal(t, "STABLE", p.Signals.MemTrend)
	assert.Equal(t, PlacementHeadroom{EligibleNodesCount: 1, MinFreeCPU: 1, MaxFreeCPU: 1, MinFreeMemMB: 1024, MaxFreeMemMB: 1024}, p.PlacementHeadroom)
	require.Len(t, p.NodesHeadroom, 1)
	assert.Equal(t, "worker", p.NodesHeadroom[0].NodeID)
}
