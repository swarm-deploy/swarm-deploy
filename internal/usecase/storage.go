package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/docker/docker/api/types/mount"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/application/analyzer"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// Storage combines journal evidence with the current Swarm inventory for HTTP and Assistant.
type Storage struct {
	reader   domain.StorageReader
	nodes    swarm.NodeManager
	services swarm.ServiceManager
}

// NewStorage creates the read-only storage use case when Node Journal is configured.
func NewStorage(reader domain.StorageReader, nodes swarm.NodeManager, services swarm.ServiceManager) *Storage {
	return &Storage{reader: reader, nodes: nodes, services: services}
}

// ClusterStorageOverview describes coverage of the current Swarm by each snapshot type.
type ClusterStorageOverview struct {
	domain.ClusterStorageOverview
	// Nodes includes current Swarm nodes and any retained observations from former nodes.
	Nodes []NodeStorageBrief `json:"nodes"`
	// ExpectedNodes counts current Swarm nodes.
	ExpectedNodes uint32 `json:"expected_nodes"`
	// FreshFilesystemsNodes counts expected nodes with a fresh filesystem snapshot.
	FreshFilesystemsNodes uint32 `json:"fresh_filesystems_nodes"`
	// FreshVolumesNodes counts expected nodes with a fresh volume inventory.
	FreshVolumesNodes uint32 `json:"fresh_volumes_nodes"`
}

// NodeStorageBrief identifies the node and its coverage in the current Swarm.
type NodeStorageBrief struct {
	domain.NodeStorageBrief
	// Hostname is the current Swarm hostname, if known.
	Hostname string `json:"hostname"`
	// Expected indicates current Swarm membership.
	Expected bool `json:"expected"`
}

// GetClusterStorageOverview adds nodes without reports while keeping the journal's fresh totals.
func (s *Storage) GetClusterStorageOverview(ctx context.Context) (ClusterStorageOverview, error) {
	overview, err := s.reader.GetClusterStorageOverview(ctx)
	if err != nil {
		return ClusterStorageOverview{}, err
	}
	nodes, err := s.nodes.List(ctx)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = swarm.NewDockerUnavailableError(err)
		}
		return ClusterStorageOverview{}, fmt.Errorf("read Swarm nodes: %w", err)
	}
	observed := make(map[string]domain.NodeStorageBrief, len(overview.Nodes))
	for _, brief := range overview.Nodes {
		observed[brief.NodeID] = brief
	}
	result := ClusterStorageOverview{
		ClusterStorageOverview: overview,
		Nodes:                  make([]NodeStorageBrief, 0, len(nodes)+len(observed)),
	}
	for _, node := range nodes {
		brief := observed[node.ID]
		delete(observed, node.ID)
		brief.NodeID = node.ID
		result.Nodes = append(result.Nodes, NodeStorageBrief{
			NodeStorageBrief: brief, Hostname: node.Hostname, Expected: true,
		})
		result.ExpectedNodes++
		if fresh(brief.FilesystemsState) {
			result.FreshFilesystemsNodes++
		}
		if fresh(brief.VolumesState) {
			result.FreshVolumesNodes++
		}
	}
	for _, brief := range observed {
		result.Nodes = append(result.Nodes, NodeStorageBrief{NodeStorageBrief: brief})
	}
	slices.SortFunc(result.Nodes, func(a, b NodeStorageBrief) int { return strings.Compare(a.NodeID, b.NodeID) })
	return result, nil
}

func fresh(state *domain.SnapshotState) bool {
	return state != nil && !state.Stale
}

// VolumeReference is a service specification reference by name. Actual mounts are in Attachments.
type VolumeReference struct {
	// ServiceName is the full Swarm service name.
	ServiceName string `json:"service_name"`
	// StackName is the Docker stack namespace, if any.
	StackName string `json:"stack_name"`
	analyzer.VolumePlacement
}

// VolumeSummary combines the inventory with current named volume references.
type VolumeSummary struct {
	domain.VolumeSummary
	// References lists matching service specifications, including scaled-down services.
	References []VolumeReference `json:"references"`
	// ReferencesAvailable distinguishes a failed service inventory from an empty reference list.
	ReferencesAvailable bool `json:"references_available"`
}

// NodeStorageDetail includes the latest independent snapshots and service references.
type NodeStorageDetail struct {
	domain.NodeStorageDetail
	// Volumes includes every observed volume on this node.
	Volumes []VolumeSummary `json:"volumes"`
}

// ClusterVolumes retains the journal's filtered order.
type ClusterVolumes struct {
	// Volumes contains one entry per node and volume name.
	Volumes []VolumeSummary `json:"volumes"`
}

// VolumeProfile combines the current volume instance and its history with service references.
type VolumeProfile struct {
	domain.VolumeProfile
	// Summary identifies the instance and its current specification references.
	Summary VolumeSummary `json:"summary"`
}

// GetNodeStorageDetail returns filesystem observations and local volumes on one node.
func (s *Storage) GetNodeStorageDetail(ctx context.Context, nodeID string) (NodeStorageDetail, error) {
	detail, err := s.reader.GetNodeStorageDetail(ctx, nodeID)
	if err != nil {
		return NodeStorageDetail{}, err
	}
	return NodeStorageDetail{NodeStorageDetail: detail, Volumes: s.enrichVolumes(ctx, detail.Volumes)}, nil
}

// ListClusterVolumes applies filters before enrichment to preserve the journal's sorting and limits.
func (s *Storage) ListClusterVolumes(ctx context.Context, q domain.VolumeQuery) (ClusterVolumes, error) {
	list, err := s.reader.ListClusterVolumes(ctx, q)
	if err != nil {
		return ClusterVolumes{}, err
	}
	return ClusterVolumes{Volumes: s.enrichVolumes(ctx, list.Volumes)}, nil
}

// GetVolumeProfile returns one node-scoped instance and its placement risks.
func (s *Storage) GetVolumeProfile(ctx context.Context, nodeID, name string, days uint32) (VolumeProfile, error) {
	profile, err := s.reader.GetVolumeProfile(ctx, nodeID, name, days)
	if err != nil {
		return VolumeProfile{}, err
	}
	volumes := s.enrichVolumes(ctx, []domain.VolumeSummary{profile.Summary})
	return VolumeProfile{VolumeProfile: profile, Summary: volumes[0]}, nil
}

func (s *Storage) enrichVolumes(ctx context.Context, volumes []domain.VolumeSummary) []VolumeSummary {
	result := make([]VolumeSummary, len(volumes))
	if len(volumes) == 0 {
		return result
	}
	services, err := s.services.ListServices(ctx, swarm.ListServicesFilter{})
	var nodes []swarm.Node
	if err == nil {
		nodes, _ = s.nodes.List(ctx)
	}
	references := volumeReferences(services)
	for i, volume := range volumes {
		summary := VolumeSummary{
			VolumeSummary: volume, ReferencesAvailable: err == nil, References: []VolumeReference{},
		}
		var observedNodeID string
		if volume.Driver == "local" && fresh(volume.VolumesState) {
			observedNodeID = volume.NodeID
		}
		for _, service := range references[volume.VolumeName] {
			var constraints []string
			if placement := service.ServiceSpec.TaskTemplate.Placement; placement != nil {
				constraints = placement.Constraints
			}
			summary.References = append(summary.References, VolumeReference{
				ServiceName: service.FullName, StackName: service.Stack,
				VolumePlacement: analyzer.AnalyzeVolumePlacement(nodes, constraints, observedNodeID),
			})
		}
		result[i] = summary
	}
	return result
}

func volumeReferences(services []swarm.StackService) map[string][]swarm.StackService {
	references := make(map[string][]swarm.StackService)
	for _, service := range services {
		spec := service.ServiceSpec.TaskTemplate.ContainerSpec
		if spec == nil {
			continue
		}
		seen := make(map[string]bool)
		for _, m := range spec.Mounts {
			if m.Type != mount.TypeVolume || m.Source == "" || seen[m.Source] {
				continue
			}
			if m.VolumeOptions != nil && m.VolumeOptions.DriverConfig != nil {
				driver := m.VolumeOptions.DriverConfig
				if (driver.Name != "" && driver.Name != "local") || len(driver.Options) > 0 {
					continue
				}
			}
			seen[m.Source] = true
			references[m.Source] = append(references[m.Source], service)
		}
	}
	return references
}
