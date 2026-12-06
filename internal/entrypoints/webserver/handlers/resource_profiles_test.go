package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain/journalmock"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"go.uber.org/mock/gomock"
)

func TestResourceProfileHTTPEndpoints(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockResourceProfileReader(ctrl)
	services := swarm.NewMockServiceManager(ctrl)
	nodes := swarm.NewMockNodeManager(ctrl)
	svc := dockerswarm.Service{Spec: dockerswarm.ServiceSpec{
		Annotations: dockerswarm.Annotations{Name: "api"},
		Mode:        dockerswarm.ServiceMode{Replicated: &dockerswarm.ReplicatedService{Replicas: new(uint64(2))}},
		TaskTemplate: dockerswarm.TaskSpec{Resources: &dockerswarm.ResourceRequirements{
			Limits:       &dockerswarm.Limit{NanoCPUs: 1000000000, MemoryBytes: 512 << 20},
			Reservations: &dockerswarm.Resources{NanoCPUs: 250000000, MemoryBytes: 128 << 20},
		}},
	}}
	services.EXPECT().Inspect(gomock.Any(), "api").Return(svc, nil)
	nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{{ID: "node-1", Status: "ready", Availability: "active"}}, nil)
	now := time.Now().UTC()
	reader.EXPECT().GetServiceResourceProfile(gomock.Any(), "api", 24*time.Hour).Return(domain.ServiceResourceProfile{
		Usage:               domain.ResourceUsage{CPUP95: 0.5, MemMaxMB: 480},
		Signals:             domain.ResourceSignals{MemTrend: "MONOTONIC_GROWTH", LeakingContainers: []domain.LeakingContainer{{TaskID: "task-1", NodeID: "node-1", SlopeMBPerHour: 10}}},
		ContainerDetailFrom: &now,
		NodesHeadroom:       []domain.LiveNodeHeadroom{{NodeID: "node-1", CollectedAt: now, Headroom: domain.NodeHeadroom{FreeCPU: 2, FreeMemMB: 256}}},
		ObservedContainers:  1,
	}, nil)
	reader.EXPECT().GetContainerTimeline(gomock.Any(), "task-1", "", 7*24*time.Hour).Return(domain.ContainerTimeline{
		Container: domain.ContainerMetadata{TaskID: "task-1", Kind: "swarm_task"}, Points: []domain.TimelinePoint{{BucketTS: now, OOMKills: 1, MemMaxMB: 512}},
	}, nil)
	reader.EXPECT().GetNodeTopConsumers(gomock.Any(), "node-1", time.Hour, 3, domain.ConsumerSortOOM).Return(domain.NodeTopConsumers{
		Containers: []domain.TopConsumer{{Container: domain.ContainerMetadata{Kind: "standalone", WorkloadName: "noisy"}, OOMKills: 3}},
	}, nil)
	h := &handler{profiles: usecase.NewResourceProfiles(reader, nil, services, nodes)}
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)
	for _, tc := range []struct {
		url  string
		want []string
	}{
		{"/api/v1/swarm/services/api/resource-profile", []string{`"cpu_limit":1`, `"mem_limit_mb":512`, `"cpu_reservation":0.25`, `"mem_reservation_mb":128`, `"replicas":2`, `"cpu_p95":0.5`, `"mem_trend":"MONOTONIC_GROWTH"`, `"eligible_nodes_count":1`, `"min_free_mem_mb":256`}},
		{"/api/v1/swarm/tasks/task-1/resource-timeline?window=7d", []string{`"kind":"swarm_task"`, `"task_id":"task-1"`, `"oom_kills":1`, `"mem_max_mb":512`}},
		{"/api/v1/nodes/node-1/top-consumers?limit=3&sortBy=oom_kills", []string{`"kind":"standalone"`, `"workload_name":"noisy"`, `"oom_kills":3`}},
	} {
		t.Run(tc.url, func(t *testing.T) {
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.url, nil))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			for _, want := range tc.want {
				assert.Contains(t, rec.Body.String(), want)
			}
		})
	}
}

func TestResourceProfileHTTPDisabledAndErrors(t *testing.T) {
	h := &handler{}
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)
	for _, tc := range []struct {
		url    string
		status int
	}{
		{"/api/v1/swarm/services/api/resource-profile", 404},
		{"/api/v1/swarm/tasks/task-1/resource-timeline", 404},
		{"/api/v1/nodes/node-1/top-consumers", 404},
		{"/api/v1/swarm/services/api/resource-profile?window=2h", 400},
		{"/api/v1/nodes/node-1/top-consumers?sortBy=bad", 400},
		{"/api/v1/nodes/node-1/top-consumers?limit=0", 400},
	} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.url, nil))
		assert.Equal(t, tc.status, rec.Code, tc.url+": "+rec.Body.String())
	}
	reader := journalmock.NewMockResourceProfileReader(gomock.NewController(t))
	h.profiles = usecase.NewResourceProfiles(reader, nil, nil, nil)
	reader.EXPECT().GetContainerTimeline(gomock.Any(), "missing", "", 24*time.Hour).Return(domain.ContainerTimeline{}, domain.ErrResourceProfileNotFound)
	reader.EXPECT().GetNodeTopConsumers(gomock.Any(), "node-1", time.Hour, 10, domain.ConsumerSortMemory).Return(domain.NodeTopConsumers{}, domain.ErrJournalUnavailable)
	for _, tc := range []struct {
		url    string
		status int
	}{
		{"/api/v1/swarm/tasks/missing/resource-timeline", 404},
		{"/api/v1/nodes/node-1/top-consumers", 502},
	} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.url, nil))
		assert.Equal(t, tc.status, rec.Code, rec.Body.String())
	}
}
