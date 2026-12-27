package analyzer

import (
	"slices"

	"github.com/moby/swarmkit/v2/manager/constraint"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// VolumePlacement describes where a service may use a named local volume according to its constraints.
// A matching node is only a candidate, even if it is the sole match.
type VolumePlacement struct {
	// MatchingNodeIDs lists all nodes satisfying the complete set of constraints.
	MatchingNodeIDs []string `json:"matching_node_ids"`
	// Placement describes the risk for this volume instance, or unknown without reliable evidence.
	Placement string `json:"placement"`
}

// AnalyzeVolumePlacement compares current constraints with the node of a fresh local volume observation.
func AnalyzeVolumePlacement(nodes []swarm.Node, raw []string, observedNodeID string) VolumePlacement {
	result := VolumePlacement{MatchingNodeIDs: []string{}, Placement: "unknown"}
	constraints, err := constraint.Parse(raw)
	if err != nil || len(nodes) == 0 || observedNodeID == "" {
		return result
	}
	for _, node := range nodes {
		if constraint.NodeMatches(constraints, node.ConstraintNode()) {
			result.MatchingNodeIDs = append(result.MatchingNodeIDs, node.ID)
		}
	}
	slices.Sort(result.MatchingNodeIDs)
	switch {
	case len(result.MatchingNodeIDs) == 0:
		result.Placement = "none"
	case len(result.MatchingNodeIDs) > 1:
		result.Placement = "multiple"
	case result.MatchingNodeIDs[0] == observedNodeID:
		result.Placement = "match"
	default:
		result.Placement = "mismatch"
	}
	return result
}
