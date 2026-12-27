package tools

import (
	"context"
	"errors"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
)

const storageVolumeLimit = 25

type storageNodeRequest struct {
	NodeID string `json:"node_id"`
}

type storageVolumeRequest struct {
	NodeID     string `json:"node_id"`
	VolumeName string `json:"volume_name"`
}

type storageUnusedRequest struct {
	NodeID string `json:"node_id"`
}

type storageNodeResult struct {
	usecase.NodeStorageDetail
	TotalVolumes int  `json:"total_volumes"`
	Truncated    bool `json:"truncated"`
}

type storageUnusedResult struct {
	usecase.ClusterVolumes
	Truncated bool `json:"truncated"`
}

func storageTools(storage *usecase.Storage) []routing.Tool {
	node := map[string]any{"type": "string", "minLength": 1, "description": "Exact Swarm node ID."}
	return []routing.Tool{
		storageTool(config.AssistantToolNameClusterStorageOverviewGet,
			"Read fresh disk and volume totals, independent node coverage, read-only filesystems and forecasts. "+
				"Report incomplete capacity, missing snapshots and the fraction of measured volumes.",
			[]string{}, map[string]any{}, func(ctx context.Context, _ struct{}) (any, error) {
				return storage.GetClusterStorageOverview(ctx)
			}),
		storageTool(config.AssistantToolNameClusterNodeStorageGet,
			"Read one node's filesystems, forecasts and largest local volumes. Check each snapshot time and "+
				"staleness independently. If truncated, only the first 25 volumes are shown.",
			[]string{"node_id"}, map[string]any{"node_id": node},
			func(ctx context.Context, req storageNodeRequest) (any, error) {
				id := strings.TrimSpace(req.NodeID)
				if id == "" {
					return nil, errors.New("node_id is required")
				}
				detail, err := storage.GetNodeStorageDetail(ctx, id)
				if err != nil {
					return nil, err
				}
				count := len(detail.Volumes)
				detail.Volumes = detail.Volumes[:min(count, storageVolumeLimit)]
				return storageNodeResult{
					NodeStorageDetail: detail, TotalVolumes: count, Truncated: count > storageVolumeLimit,
				}, nil
			}),
		storageTool(config.AssistantToolNameClusterVolumeProfileGet,
			"Read a local volume by exact node ID and name, its seven-day history, container mounts and "+
				"service specification references. Only attachments show actual usage. Compare sized_at with "+
				"the inventory time. Constraints identify possible nodes, not guaranteed scheduling.",
			[]string{"node_id", "volume_name"}, map[string]any{
				"node_id": node, "volume_name": map[string]any{"type": "string", "minLength": 1},
			}, func(ctx context.Context, req storageVolumeRequest) (any, error) {
				id, name := strings.TrimSpace(req.NodeID), strings.TrimSpace(req.VolumeName)
				if id == "" || name == "" {
					return nil, errors.New("node_id and volume_name are required")
				}
				return storage.GetVolumeProfile(ctx, id, name, 0)
			}),
		storageTool(config.AssistantToolNameClusterUnusedVolumeList,
			"List up to 25 volumes without container attachments at their last inventory, optionally by node. "+
				"Check coverage with cluster_storage_overview_get. UNUSED means «Без подключений». "+
				"Scaled-down services may still reference the name. Never infer that deletion is safe.",
			[]string{}, map[string]any{"node_id": node},
			func(ctx context.Context, req storageUnusedRequest) (any, error) {
				list, err := storage.ListClusterVolumes(ctx, domain.VolumeQuery{
					NodeID: strings.TrimSpace(req.NodeID), Status: "UNUSED", Limit: storageVolumeLimit + 1,
				})
				if err != nil {
					return nil, err
				}
				truncated := len(list.Volumes) > storageVolumeLimit
				if truncated {
					list.Volumes = list.Volumes[:storageVolumeLimit]
				}
				return storageUnusedResult{ClusterVolumes: list, Truncated: truncated}, nil
			}),
	}
}

func storageTool[Query any](
	name config.AssistantToolName, description string, required []string,
	properties map[string]any, read func(context.Context, Query) (any, error),
) readTool[Query] {
	var query Query
	return readTool[Query]{
		definition: routing.ToolDefinition{
			Name: name, Category: "storage", Description: description, Request: query,
			ParametersJSONSchema: resourceToolSchema(required, properties), IncidentInvestigation: true,
		},
		read: read,
	}
}
