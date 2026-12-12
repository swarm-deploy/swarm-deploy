package journal

import (
	"context"
	"fmt"
	"strings"
	"time"

	metricsv1 "github.com/swarm-deploy/node-journal/pkg/grpc-api/nodejournal/metrics/v1"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var _ domain.ResourceProfileReader = (*Client)(nil)

// GetServiceResourceProfile reads profile metrics using the existing journal connection.
func (c *Client) GetServiceResourceProfile(
	ctx context.Context, serviceName string, window time.Duration,
) (domain.ServiceResourceProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	p, err := c.profiles.GetServiceResourceProfile(ctx, &metricsv1.GetServiceResourceProfileRequest{
		ServiceName: serviceName, Window: durationpb.New(window),
	})
	if err != nil {
		return domain.ServiceResourceProfile{}, resourceError(err)
	}
	result := domain.ServiceResourceProfile{
		Usage: domain.ResourceUsage{
			CPUAvg: p.GetCpuAvg(), CPUP95: p.GetCpuP95(), CPUMax: p.GetCpuMax(),
			CPUThrottledRatio: p.GetCpuThrottledRatio(), MemAvgMB: p.GetMemAvgMb(),
			MemP95MB: p.GetMemP95Mb(), MemMaxMB: p.GetMemMaxMb(),
		},
		Signals: domain.ResourceSignals{
			OOMKillsTotal: int64(p.GetOomKillsTotal()), //nolint:gosec // Observations use signed counts in Node Journal storage.
			MemTrend:      p.GetMemTrend().String(), MemSkewRatio: p.GetMemSkewRatio(), CPUSkewRatio: p.GetCpuSkewRatio(),
			LeakingContainers: make([]domain.LeakingContainer, 0, len(p.GetLeakingContainers())),
		},
		ObservedContainers:     int64(p.GetObservedContainers()), //nolint:gosec // Bounded retained observations.
		ActiveTasksMax:         int64(p.GetActiveTasksMax()),     //nolint:gosec // Bounded by retained task observations.
		ContainerDetailFrom:    observationTime(p.GetContainerDetailFrom()),
		ContainerDetailThrough: observationTime(p.GetContainerDetailThrough()),
		NodesHeadroom:          make([]domain.LiveNodeHeadroom, 0, len(p.GetNodesHeadroom())),
	}
	for _, leak := range p.GetLeakingContainers() {
		result.Signals.LeakingContainers = append(result.Signals.LeakingContainers, domain.LeakingContainer{
			ContainerID: leak.GetContainerId(), TaskID: leak.GetTaskId(), NodeID: leak.GetNodeId(),
			SlopeMBPerHour: leak.GetSlopeMbPerHour(), RSquared: leak.GetRSquared(),
		})
	}
	for _, node := range p.GetNodesHeadroom() {
		if node.GetHeadroom() == nil || observationTime(node.GetCollectedAt()) == nil {
			continue
		}
		result.NodesHeadroom = append(result.NodesHeadroom, domain.LiveNodeHeadroom{
			NodeID: node.GetNodeId(), CollectedAt: node.GetCollectedAt().AsTime(), Headroom: nodeHeadroom(node.GetHeadroom()),
		})
	}
	return result, nil
}

// GetContainerTimeline reads the journal's five-minute points, without downsampling.
func (c *Client) GetContainerTimeline(
	ctx context.Context, taskID, containerID string, window time.Duration,
) (domain.ContainerTimeline, error) {
	if (taskID == "") == (containerID == "") {
		return domain.ContainerTimeline{}, fmt.Errorf(
			"%w: exactly one of task_id or container_id is required", domain.ErrJournalQueryInvalid,
		)
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	request := &metricsv1.GetContainerTimelineRequest{Window: durationpb.New(window)}
	if taskID != "" {
		request.Selector = &metricsv1.GetContainerTimelineRequest_TaskId{TaskId: taskID}
	} else {
		request.Selector = &metricsv1.GetContainerTimelineRequest_ContainerId{ContainerId: containerID}
	}
	response, err := c.profiles.GetContainerTimeline(ctx, request)
	if err != nil {
		return domain.ContainerTimeline{}, resourceError(err)
	}
	result := domain.ContainerTimeline{
		Container: containerMetadata(response.GetContainer()),
		Points:    make([]domain.TimelinePoint, 0, len(response.GetPoints())),
	}
	for _, point := range response.GetPoints() {
		if observationTime(point.GetBucketTs()) == nil {
			return domain.ContainerTimeline{}, fmt.Errorf("node journal returned an invalid timeline timestamp")
		}
		result.Points = append(result.Points, domain.TimelinePoint{
			BucketTS: point.GetBucketTs().AsTime(), CPUAvg: point.GetCpuAvg(), CPUMax: point.GetCpuMax(),
			CPUThrottledRatio: point.GetCpuThrottledRatio(), MemAvgMB: point.GetMemAvgMb(),
			MemMaxMB: point.GetMemMaxMb(),
			OOMKills: int64(point.GetOomKills()), //nolint:gosec // Signed count in journal storage.
		})
	}
	return result, nil
}

// GetNodeTopConsumers reads ranked containers, including compose and standalone workloads.
func (c *Client) GetNodeTopConsumers(
	ctx context.Context, nodeID string, window time.Duration, limit int, sortBy domain.ConsumerSort,
) (domain.NodeTopConsumers, error) {
	sort := metricsv1.ConsumerSort_MEM_MAX
	switch sortBy {
	case domain.ConsumerSortMemory:
	case domain.ConsumerSortCPU:
		sort = metricsv1.ConsumerSort_CPU_MAX
	case domain.ConsumerSortOOM:
		sort = metricsv1.ConsumerSort_OOM_KILLS
	default:
		return domain.NodeTopConsumers{}, fmt.Errorf("%w: invalid sort_by", domain.ErrJournalQueryInvalid)
	}
	if limit < 1 || limit > 1000 {
		return domain.NodeTopConsumers{}, fmt.Errorf("%w: limit must be between 1 and 1000", domain.ErrJournalQueryInvalid)
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	response, err := c.profiles.GetNodeTopConsumers(ctx, &metricsv1.GetNodeTopConsumersRequest{
		NodeId: nodeID, Window: durationpb.New(window), Limit: uint32(limit), SortBy: sort,
	})
	if err != nil {
		return domain.NodeTopConsumers{}, resourceError(err)
	}
	result := domain.NodeTopConsumers{Containers: make([]domain.TopConsumer, 0, len(response.GetContainers()))}
	if response.GetHeadroom() != nil {
		headroom := nodeHeadroom(response.GetHeadroom())
		result.Headroom = &headroom
	}
	for _, consumer := range response.GetContainers() {
		result.Containers = append(result.Containers, domain.TopConsumer{
			Container: containerMetadata(consumer.GetContainer()), MemMaxMB: consumer.GetMemMaxMb(),
			CPUMax:   consumer.GetCpuMax(),
			OOMKills: int64(consumer.GetOomKills()), //nolint:gosec // Signed count in journal storage.
		})
	}
	return result, nil
}

func nodeHeadroom(h *metricsv1.NodeHeadroom) domain.NodeHeadroom {
	const mib = 1 << 20
	return domain.NodeHeadroom{
		TotalCPU: h.GetTotalCpuCores(), FreeCPU: h.GetFreeCpuCores(),
		TotalMemMB: float64(h.GetTotalMemBytes()) / mib, FreeMemMB: float64(h.GetAvailableMemBytes()) / mib,
	}
}

func containerMetadata(c *metricsv1.ContainerMetadata) domain.ContainerMetadata {
	return domain.ContainerMetadata{
		ContainerID: c.GetContainerId(), Kind: strings.ToLower(c.GetKind().String()),
		WorkloadName: c.GetWorkloadName(), TaskID: c.GetTaskId(), Slot: int64(c.GetSlot()), NodeID: c.GetNodeId(),
	}
}

func observationTime(ts *timestamppb.Timestamp) *time.Time {
	if ts == nil || !ts.IsValid() {
		return nil
	}
	t := ts.AsTime()
	return &t
}

func resourceError(err error) error {
	code := status.Code(err)
	if code == codes.Unimplemented {
		return fmt.Errorf("%w: resource profiles not supported by node journal", domain.ErrJournalUnavailable)
	}
	if code == codes.NotFound {
		return fmt.Errorf("%w: no resource observations", domain.ErrResourceProfileNotFound)
	}
	return mapError(err)
}
