package journal

//go:generate go run -mod=mod go.uber.org/mock/mockgen -destination=resource_profile_client_mock_test.go -package=journal github.com/swarm-deploy/node-journal/pkg/grpc-api/nodejournal/metrics/v1 ResourceProfileServiceClient

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metricsv1 "github.com/swarm-deploy/node-journal/pkg/grpc-api/nodejournal/metrics/v1"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestResourceProfileGRPCContract(t *testing.T) {
	reader := NewMockResourceProfileServiceClient(gomock.NewController(t))
	c := &Client{profiles: reader}
	timestamp := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	ts := timestamppb.New(timestamp)
	reader.EXPECT().GetServiceResourceProfile(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, req *metricsv1.GetServiceResourceProfileRequest, _ ...grpc.CallOption) (*metricsv1.GetServiceResourceProfileResponse, error) {
			assert.Equal(t, "prod_api", req.GetServiceName())
			assert.Equal(t, 7*24*time.Hour, req.GetWindow().AsDuration())
			_, hasDeadline := ctx.Deadline()
			assert.True(t, hasDeadline)
			return &metricsv1.GetServiceResourceProfileResponse{
				CpuAvg: 0.2, CpuP95: 0.5, CpuMax: 1.2, CpuThrottledRatio: 0.2,
				MemAvgMb: 120, MemP95Mb: 200, MemMaxMb: 300, OomKillsTotal: 2,
				MemTrend: metricsv1.MemoryTrend_MONOTONIC_GROWTH, MemSkewRatio: 2.1, CpuSkewRatio: 1.3, ObservedContainers: 3, ActiveTasksMax: 2,
				LeakingContainers: []*metricsv1.LeakingContainer{{TaskId: "task", ContainerId: "container", NodeId: "node", SlopeMbPerHour: 7, RSquared: 0.8}},
				NodesHeadroom: []*metricsv1.LiveNodeHeadroom{{NodeId: "node", CollectedAt: ts, Headroom: &metricsv1.NodeHeadroom{
					TotalCpuCores: 4, FreeCpuCores: 0.5, TotalMemBytes: 8192 << 20, AvailableMemBytes: 1536 << 20,
				}}},
				ContainerDetailFrom: ts, ContainerDetailThrough: ts,
			}, nil
		})
	p, err := c.GetServiceResourceProfile(t.Context(), "prod_api", 7*24*time.Hour)
	require.NoError(t, err)
	assert.Equal(t, domain.ResourceUsage{CPUAvg: 0.2, CPUP95: 0.5, CPUMax: 1.2, CPUThrottledRatio: 0.2, MemAvgMB: 120, MemP95MB: 200, MemMaxMB: 300}, p.Usage)
	assert.Equal(t, "MONOTONIC_GROWTH", p.Signals.MemTrend)
	assert.Equal(t, int64(2), p.Signals.OOMKillsTotal)
	require.Len(t, p.Signals.LeakingContainers, 1)
	assert.Equal(t, domain.LeakingContainer{TaskID: "task", ContainerID: "container", NodeID: "node", SlopeMBPerHour: 7, RSquared: 0.8}, p.Signals.LeakingContainers[0])
	require.Len(t, p.NodesHeadroom, 1)
	assert.Equal(t, domain.NodeHeadroom{TotalCPU: 4, FreeCPU: 0.5, TotalMemMB: 8192, FreeMemMB: 1536}, p.NodesHeadroom[0].Headroom)
	assert.Equal(t, &timestamp, p.ContainerDetailFrom)

	for _, tc := range []struct{ task, container string }{{"task", ""}, {"", "container"}} {
		reader.EXPECT().GetContainerTimeline(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req *metricsv1.GetContainerTimelineRequest, _ ...grpc.CallOption) (*metricsv1.GetContainerTimelineResponse, error) {
			assert.Equal(t, tc.task, req.GetTaskId())
			assert.Equal(t, tc.container, req.GetContainerId())
			assert.Equal(t, time.Hour, req.GetWindow().AsDuration())
			return &metricsv1.GetContainerTimelineResponse{
				Container: &metricsv1.ContainerMetadata{ContainerId: "container", Kind: metricsv1.ContainerKind_SWARM_TASK, TaskId: "task", Slot: 1, NodeId: "node", WorkloadName: "prod_api"},
				Points:    []*metricsv1.TimelinePoint{{BucketTs: ts, MemMaxMb: 350, OomKills: 1, CpuMax: 0.7}},
			}, nil
		})
		timeline, err := c.GetContainerTimeline(t.Context(), tc.task, tc.container, time.Hour)
		require.NoError(t, err)
		assert.Equal(t, "swarm_task", timeline.Container.Kind)
		require.Len(t, timeline.Points, 1)
		assert.Equal(t, timestamp, timeline.Points[0].BucketTS)
		assert.Equal(t, int64(1), timeline.Points[0].OOMKills)
	}
	for _, tc := range []struct {
		sort  domain.ConsumerSort
		proto metricsv1.ConsumerSort
	}{
		{domain.ConsumerSortMemory, metricsv1.ConsumerSort_MEM_MAX},
		{domain.ConsumerSortCPU, metricsv1.ConsumerSort_CPU_MAX},
		{domain.ConsumerSortOOM, metricsv1.ConsumerSort_OOM_KILLS},
	} {
		reader.EXPECT().GetNodeTopConsumers(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req *metricsv1.GetNodeTopConsumersRequest, _ ...grpc.CallOption) (*metricsv1.GetNodeTopConsumersResponse, error) {
			assert.Equal(t, "node", req.GetNodeId())
			assert.Equal(t, uint32(10), req.GetLimit())
			assert.Equal(t, time.Hour, req.GetWindow().AsDuration())
			assert.Equal(t, tc.proto, req.GetSortBy())
			return &metricsv1.GetNodeTopConsumersResponse{Containers: []*metricsv1.TopConsumer{
				{Container: &metricsv1.ContainerMetadata{Kind: metricsv1.ContainerKind_COMPOSE, WorkloadName: "compose"}, MemMaxMb: 1234},
				{Container: &metricsv1.ContainerMetadata{Kind: metricsv1.ContainerKind_STANDALONE, WorkloadName: "standalone"}, OomKills: 3},
			}}, nil
		})
		consumers, err := c.GetNodeTopConsumers(t.Context(), "node", time.Hour, 10, tc.sort)
		require.NoError(t, err)
		assert.Nil(t, consumers.Headroom)
		require.Len(t, consumers.Containers, 2)
		assert.Equal(t, "compose", consumers.Containers[0].Container.Kind)
		assert.Equal(t, "standalone", consumers.Containers[1].Container.Kind)
		assert.Equal(t, int64(3), consumers.Containers[1].OOMKills)
	}
}

func TestResourceProfileGRPCErrors(t *testing.T) {
	reader := NewMockResourceProfileServiceClient(gomock.NewController(t))
	c := &Client{profiles: reader}
	reader.EXPECT().GetServiceResourceProfile(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Unimplemented, "unsupported"))
	_, err := c.GetServiceResourceProfile(t.Context(), "api", time.Hour)
	assert.ErrorIs(t, err, domain.ErrJournalUnavailable)
	reader.EXPECT().GetContainerTimeline(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "missing"))
	_, err = c.GetContainerTimeline(t.Context(), "task", "", time.Hour)
	assert.ErrorIs(t, err, domain.ErrResourceProfileNotFound)
	_, err = c.GetContainerTimeline(t.Context(), "task", "container", time.Hour)
	assert.ErrorIs(t, err, domain.ErrJournalQueryInvalid)
	_, err = c.GetNodeTopConsumers(t.Context(), "node", time.Hour, 1001, domain.ConsumerSortMemory)
	assert.ErrorIs(t, err, domain.ErrJournalQueryInvalid)
}
