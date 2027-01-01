package usecase

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/moby/swarmkit/v2/manager/constraint"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// ConfiguredResources describes per-replica limits and reservations. Zero limits mean unlimited.
type ConfiguredResources struct {
	// CPULimit is the configured limit in cores.
	CPULimit float64 `json:"cpu_limit"`
	// CPUReservation is the configured reservation in cores.
	CPUReservation float64 `json:"cpu_reservation"`
	// MemLimitMB is the configured memory limit in MiB.
	MemLimitMB float64 `json:"mem_limit_mb"`
	// MemReservationMB is the configured memory reservation in MiB.
	MemReservationMB float64 `json:"mem_reservation_mb"`
	// Replicas is the configured replica count (zero for global services).
	Replicas int64 `json:"replicas"`
	// Mode identifies replicated, global or job scheduling.
	Mode string `json:"mode"`
}

// PlacementHeadroom summarizes fresh headroom only on ready, active, placement-matching nodes.
type PlacementHeadroom struct {
	// EligibleNodesCount counts matching nodes with current headroom observations.
	EligibleNodesCount int `json:"eligible_nodes_count"`
	// MinFreeMemMB is the smallest observed available memory in MiB.
	MinFreeMemMB float64 `json:"min_free_mem_mb"`
	// MaxFreeMemMB is the largest observed available memory in MiB.
	MaxFreeMemMB float64 `json:"max_free_mem_mb"`
	// MinFreeCPU is the smallest observed free CPU in cores.
	MinFreeCPU float64 `json:"min_free_cpu"`
	// MaxFreeCPU is the largest observed free CPU in cores.
	MaxFreeCPU float64 `json:"max_free_cpu"`
}

// EnrichedResourceProfile combines journal evidence with service configuration and placement.
type EnrichedResourceProfile struct {
	// ServiceName is the exact full Swarm service name.
	ServiceName string `json:"service_name"`
	// Configured holds resource settings from the catalog or live spec if uncataloged.
	Configured ConfiguredResources `json:"configured"`
	// ServiceResourceProfile includes utilization, signals, coverage and eligible node observations.
	domain.ServiceResourceProfile
	// PlacementHeadroom summarizes the filtered nodes_headroom.
	PlacementHeadroom PlacementHeadroom `json:"placement_headroom"`
}

// ResourceProfiles coordinates read-only journal, catalog and live Swarm observations.
type ResourceProfiles struct {
	reader   domain.ResourceProfileReader
	catalog  servicestore.Store
	services swarm.ServiceManager
	nodes    swarm.NodeManager
}

// NewResourceProfiles constructs the resource profile use case. The reader is mandatory;
// callers must leave the use case disabled when the journal endpoint is absent.
func NewResourceProfiles(
	reader domain.ResourceProfileReader, catalog servicestore.Store,
	services swarm.ServiceManager, nodes swarm.NodeManager,
) *ResourceProfiles {
	return &ResourceProfiles{reader: reader, catalog: catalog, services: services, nodes: nodes}
}

// GetServiceResourceProfile enriches historical observations with the catalog and live placement.
// Placement is based on current inventory, not a promise that a future task can be scheduled.
func (r *ResourceProfiles) GetServiceResourceProfile(
	ctx context.Context, name string, window time.Duration,
) (EnrichedResourceProfile, error) {
	service, err := r.services.Inspect(ctx, name)
	if err != nil {
		return EnrichedResourceProfile{}, fmt.Errorf("inspect service for resource profile: %w", err)
	}
	name = service.Spec.Name
	profile, err := r.reader.GetServiceResourceProfile(ctx, name, window)
	if err != nil {
		return EnrichedResourceProfile{}, err
	}
	configured := configuredResources(swarm.ProjectServiceSpec(service.Spec))
	if stack := labelsdict.GetStackName(service.Spec.Labels); stack != "" {
		info, findErr := r.catalog.Find(ctx, servicedomain.Filter{
			Stacks: []string{stack}, Name: strings.TrimPrefix(name, stack+"_"),
		})
		if findErr != nil {
			return EnrichedResourceProfile{}, fmt.Errorf("read service catalog for resource profile: %w", findErr)
		}
		if info != nil {
			configured = configuredResources(info.Spec)
		}
	}
	nodes, err := r.nodes.List(ctx)
	if err != nil {
		return EnrichedResourceProfile{}, fmt.Errorf("list nodes for resource profile: %w", err)
	}
	var constraints []string
	if placement := service.Spec.TaskTemplate.Placement; placement != nil {
		constraints = placement.Constraints
	}
	eligible, headroom, err := placementHeadroom(profile.NodesHeadroom, nodes, constraints)
	if err != nil {
		return EnrichedResourceProfile{}, fmt.Errorf("evaluate service placement: %w", err)
	}
	profile.NodesHeadroom = eligible
	return EnrichedResourceProfile{
		ServiceName: name, Configured: configured, ServiceResourceProfile: profile, PlacementHeadroom: headroom,
	}, nil
}

func placementHeadroom(
	headroom []domain.LiveNodeHeadroom, nodes []swarm.Node, rawConstraints []string,
) ([]domain.LiveNodeHeadroom, PlacementHeadroom, error) {
	constraints, err := constraint.Parse(rawConstraints)
	if err != nil {
		return nil, PlacementHeadroom{}, err
	}
	eligible := make(map[string]struct{}, len(nodes))
	for _, node := range nodes {
		if node.Status == "ready" && node.Availability == "active" &&
			constraint.NodeMatches(constraints, node.ConstraintNode()) {
			eligible[node.ID] = struct{}{}
		}
	}
	filtered := make([]domain.LiveNodeHeadroom, 0, len(headroom))
	var summary PlacementHeadroom
	for _, observation := range headroom {
		if _, ok := eligible[observation.NodeID]; !ok {
			continue
		}
		// Node Journal returns one live observation per node.
		delete(eligible, observation.NodeID)
		h := observation.Headroom
		if len(filtered) == 0 {
			summary.MinFreeCPU, summary.MaxFreeCPU = h.FreeCPU, h.FreeCPU
			summary.MinFreeMemMB, summary.MaxFreeMemMB = h.FreeMemMB, h.FreeMemMB
		} else {
			summary.MinFreeCPU = min(summary.MinFreeCPU, h.FreeCPU)
			summary.MaxFreeCPU = max(summary.MaxFreeCPU, h.FreeCPU)
			summary.MinFreeMemMB = min(summary.MinFreeMemMB, h.FreeMemMB)
			summary.MaxFreeMemMB = max(summary.MaxFreeMemMB, h.FreeMemMB)
		}
		filtered = append(filtered, observation)
	}
	summary.EligibleNodesCount = len(filtered)
	return filtered, summary, nil
}

func configuredResources(spec swarm.ServiceSpec) ConfiguredResources {
	const nanoCPU = 1e9
	const mib = 1 << 20
	return ConfiguredResources{
		CPULimit:         float64(spec.LimitCPUNano) / nanoCPU,
		CPUReservation:   float64(spec.RequestedCPUNano) / nanoCPU,
		MemLimitMB:       float64(spec.LimitRAMBytes) / mib,
		MemReservationMB: float64(spec.RequestedRAMBytes) / mib,
		Replicas:         int64(spec.Replicas), //nolint:gosec // Valid Docker replica count.
		Mode:             spec.Mode,
	}
}

// GetContainerTimeline reads retained five-minute points for a task or container.
func (r *ResourceProfiles) GetContainerTimeline(
	ctx context.Context, taskID, containerID string, window time.Duration,
) (domain.ContainerTimeline, error) {
	return r.reader.GetContainerTimeline(ctx, taskID, containerID, window)
}

// GetNodeTopConsumers reads the selected ranking of workloads on a node.
func (r *ResourceProfiles) GetNodeTopConsumers(
	ctx context.Context, nodeID string, window time.Duration, limit int, sortBy domain.ConsumerSort,
) (domain.NodeTopConsumers, error) {
	return r.reader.GetNodeTopConsumers(ctx, nodeID, window, limit, sortBy)
}
