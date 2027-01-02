package tools

import (
	"context"
	"fmt"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
)

// ListNodes returns current Docker Swarm nodes snapshot.
type ListNodes struct {
	nodes NodesReader
}

// NewListNodes creates swarm_node_list component.
func NewListNodes(nodesStore NodesReader) *ListNodes {
	return &ListNodes{nodes: nodesStore}
}

// Definition returns tool metadata visible to the model.
func (l *ListNodes) Definition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name:     config.AssistantToolNameSwarmNodeList,
		Category: "cluster",
		Description: "Lists Swarm nodes with status, availability and advertised plugins " +
			"(volume, network, log and other drivers) grouped by type.",
		ParametersJSONSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Request: struct{}{},
	}
}

// Execute runs swarm_node_list tool.
func (l *ListNodes) Execute(ctx context.Context, _ routing.Request) (routing.Response, error) {
	if l.nodes == nil {
		return routing.Response{}, fmt.Errorf("nodes store is not configured")
	}

	nodes, err := l.nodes.ReadAll(ctx)
	if err != nil {
		return routing.Response{}, err
	}
	payload := struct {
		Nodes []clusterdomain.Node `json:"nodes"`
	}{
		Nodes: nodes,
	}
	return routing.Response{
		Payload: payload,
	}, nil
}
