package domain

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrResourceProfileNotFound indicates no retained resource observations.
var ErrResourceProfileNotFound = errors.New("resource observations not found")

//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=resource_profile.go -destination=journalmock/mock_resource_profiles.go -package=journalmock

// ResourceProfileReader is the optional read-only Node Journal metrics port.
type ResourceProfileReader interface {
	// GetServiceResourceProfile reads per-replica usage and node headroom.
	GetServiceResourceProfile(
		ctx context.Context, serviceName string, window time.Duration,
	) (ServiceResourceProfile, error)
	// GetContainerTimeline reads retained five-minute buckets for exactly one task or container.
	GetContainerTimeline(ctx context.Context, taskID, containerID string, window time.Duration) (ContainerTimeline, error)
	// GetNodeTopConsumers reads ranked consumers of every workload kind on a node.
	GetNodeTopConsumers(
		ctx context.Context, nodeID string, window time.Duration, limit int, sortBy ConsumerSort,
	) (NodeTopConsumers, error)
}

// ConsumerSort selects a node top-consumers ranking.
type ConsumerSort string

const (
	// ConsumerSortMemory ranks by peak memory.
	ConsumerSortMemory ConsumerSort = "mem_max"
	// ConsumerSortCPU ranks by peak CPU.
	ConsumerSortCPU ConsumerSort = "cpu_max"
	// ConsumerSortOOM ranks by OOM kills.
	ConsumerSortOOM ConsumerSort = "oom_kills"
)

// DefaultTopConsumersLimit is the default size of a resource ranking.
const DefaultTopConsumersLimit = 10

// ParseResourceWindow validates the supported resource observation windows.
func ParseResourceWindow(window string) (time.Duration, error) {
	const day = 24 * time.Hour
	const week = 7 * day
	switch window {
	case "1h":
		return time.Hour, nil
	case "24h":
		return day, nil
	case "7d":
		return week, nil
	default:
		return 0, fmt.Errorf("%w: window must be 1h, 24h or 7d", ErrJournalQueryInvalid)
	}
}

// ResourceUsage represents Node Journal resource observations.
type ResourceUsage struct {
	// Average CPU in cores.
	CPUAvg float64 `json:"cpu_avg"`
	// 95th percentile CPU in cores.
	CPUP95 float64 `json:"cpu_p95"`
	// Maximum CPU in cores.
	CPUMax float64 `json:"cpu_max"`
	// CPU throttling ratio (0–1).
	CPUThrottledRatio float64 `json:"cpu_throttled_ratio"`
	// Average memory in MiB.
	MemAvgMB float64 `json:"mem_avg_mb"`
	// 95th percentile memory in MiB.
	MemP95MB float64 `json:"mem_p95_mb"`
	// Maximum memory in MiB.
	MemMaxMB float64 `json:"mem_max_mb"`
}

// LeakingContainer represents Node Journal resource observations.
type LeakingContainer struct {
	// Observed container identifier.
	ContainerID string `json:"container_id"`
	// Swarm task identifier.
	TaskID string `json:"task_id"`
	// Swarm node identifier.
	NodeID string `json:"node_id"`
	// Estimated growth in MiB per hour.
	SlopeMBPerHour float64 `json:"slope_mb_per_hour"`
	// Regression coefficient of determination.
	RSquared float64 `json:"r_squared"`
}

// ResourceSignals represents Node Journal resource observations.
type ResourceSignals struct {
	// Total observed OOM kills.
	OOMKillsTotal int64 `json:"oom_kills_total"`
	// Node Journal memory trend classification.
	MemTrend string `json:"mem_trend"`
	// Memory skew across replicas.
	MemSkewRatio float64 `json:"mem_skew_ratio"`
	// CPU skew across replicas.
	CPUSkewRatio float64 `json:"cpu_skew_ratio"`
	// Containers with monotonic memory growth.
	LeakingContainers []LeakingContainer `json:"leaking_containers"`
}

// NodeHeadroom represents Node Journal resource observations.
type NodeHeadroom struct {
	// Node CPU capacity in cores.
	TotalCPU float64 `json:"total_cpu"`
	// Free CPU in cores.
	FreeCPU float64 `json:"free_cpu"`
	// Memory capacity in MiB.
	TotalMemMB float64 `json:"total_mem_mb"`
	// Available memory in MiB.
	FreeMemMB float64 `json:"free_mem_mb"`
}

// LiveNodeHeadroom represents Node Journal resource observations.
type LiveNodeHeadroom struct {
	// Swarm node identifier.
	NodeID string `json:"node_id"`
	// Timestamp of the live observation.
	CollectedAt time.Time `json:"collected_at"`
	// Current observed free resources.
	Headroom NodeHeadroom `json:"headroom"`
}

// ServiceResourceProfile represents Node Journal resource observations.
type ServiceResourceProfile struct {
	// Per-replica observed resource usage.
	Usage ResourceUsage `json:"usage"`
	// Detected resource problems.
	Signals ResourceSignals `json:"signals"`
	// Number of containers observed in detail coverage.
	ObservedContainers int64 `json:"observed_containers"`
	// Maximum simultaneous active tasks.
	ActiveTasksMax int64 `json:"active_tasks_max"`
	// Start of available five-minute detail.
	ContainerDetailFrom *time.Time `json:"container_detail_from,omitempty"`
	// End of available five-minute detail.
	ContainerDetailThrough *time.Time `json:"container_detail_through,omitempty"`
	// Latest headroom observations.
	NodesHeadroom []LiveNodeHeadroom `json:"nodes_headroom"`
}

// ContainerMetadata represents Node Journal resource observations.
type ContainerMetadata struct {
	// Container identifier.
	ContainerID string `json:"container_id"`
	// Workload kind (swarm_task, compose, standalone).
	Kind string `json:"kind"`
	// Observed workload name.
	WorkloadName string `json:"workload_name"`
	// Swarm task identifier if applicable.
	TaskID string `json:"task_id"`
	// Swarm replica slot if applicable.
	Slot int64 `json:"slot"`
	// Swarm node identifier.
	NodeID string `json:"node_id"`
}

// TimelinePoint represents Node Journal resource observations.
type TimelinePoint struct {
	// Start of the observation bucket.
	BucketTS time.Time `json:"bucket_ts"`
	// Average CPU in cores.
	CPUAvg float64 `json:"cpu_avg"`
	// Maximum CPU in cores.
	CPUMax float64 `json:"cpu_max"`
	// CPU throttling ratio.
	CPUThrottledRatio float64 `json:"cpu_throttled_ratio"`
	// Average memory in MiB.
	MemAvgMB float64 `json:"mem_avg_mb"`
	// Maximum memory in MiB.
	MemMaxMB float64 `json:"mem_max_mb"`
	// OOM kills in the bucket.
	OOMKills int64 `json:"oom_kills"`
}

// ContainerTimeline represents Node Journal resource observations.
type ContainerTimeline struct {
	// Identity of the selected container.
	Container ContainerMetadata `json:"container"`
	// Time-ordered five-minute observations.
	Points []TimelinePoint `json:"points"`
}

// TopConsumer represents Node Journal resource observations.
type TopConsumer struct {
	// Identity of the observed container.
	Container ContainerMetadata `json:"container"`
	// Maximum memory in MiB.
	MemMaxMB float64 `json:"mem_max_mb"`
	// Maximum CPU in cores.
	CPUMax float64 `json:"cpu_max"`
	// OOM kills in the requested window.
	OOMKills int64 `json:"oom_kills"`
}

// NodeTopConsumers represents Node Journal resource observations.
type NodeTopConsumers struct {
	// Latest headroom, absent if no current observation.
	Headroom *NodeHeadroom `json:"headroom,omitempty"`
	// Ranked containers of all workload kinds.
	Containers []TopConsumer `json:"containers"`
}
