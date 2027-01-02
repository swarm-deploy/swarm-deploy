package events

import "fmt"

// NodeJoined is emitted when a new node is added to the swarm cluster.
type NodeJoined struct {
	// NodeID is a Docker Swarm node identifier.
	NodeID string
	// NodeName is a Docker Swarm node hostname.
	NodeName string
	// Role is a node role (manager or worker), when available.
	Role string
}

func (n *NodeJoined) Type() Type {
	return TypeNodeJoined
}

func (n *NodeJoined) Message() string {
	return fmt.Sprintf("Node %s joined the swarm", nodeDisplayName(n.NodeName, n.NodeID))
}

func (n *NodeJoined) Details() map[string]string {
	details := nodeDetails(n.NodeID, n.NodeName, "")
	if n.Role != "" {
		details["role"] = n.Role
	}

	return details
}

// NodeConnected is emitted when a swarm node becomes ready.
type NodeConnected struct {
	// NodeID is a Docker Swarm node identifier.
	NodeID string
	// NodeName is a Docker Swarm node hostname.
	NodeName string
	// Status is a current Docker Swarm node status.
	Status string
}

func (n *NodeConnected) Type() Type {
	return TypeNodeConnected
}

func (n *NodeConnected) Message() string {
	return fmt.Sprintf("Node %s connected", n.displayName())
}

func (n *NodeConnected) Details() map[string]string {
	return nodeDetails(n.NodeID, n.NodeName, n.Status)
}

func (n *NodeConnected) displayName() string {
	return nodeDisplayName(n.NodeName, n.NodeID)
}

// NodeDisconnected is emitted when a swarm node leaves ready state.
type NodeDisconnected struct {
	// NodeID is a Docker Swarm node identifier.
	NodeID string
	// NodeName is a Docker Swarm node hostname.
	NodeName string
	// Status is a current Docker Swarm node status.
	Status string
	// StatusMessage is the manager's message when the node left ready state.
	StatusMessage string
}

func (n *NodeDisconnected) Type() Type {
	return TypeNodeDisconnected
}

func (n *NodeDisconnected) Message() string {
	message := fmt.Sprintf("Node %s disconnected", n.displayName())
	if n.StatusMessage != "" {
		message += ": " + n.StatusMessage
	}
	return message
}

func (n *NodeDisconnected) Details() map[string]string {
	details := nodeDetails(n.NodeID, n.NodeName, n.Status)
	if n.StatusMessage != "" {
		details[AttributeStatusMessage] = n.StatusMessage
	}
	return details
}

func (n *NodeDisconnected) displayName() string {
	return nodeDisplayName(n.NodeName, n.NodeID)
}

func nodeDisplayName(nodeName, nodeID string) string {
	if nodeName != "" {
		return nodeName
	}
	if nodeID != "" {
		return nodeID
	}

	return "unknown"
}

func nodeDetails(nodeID, nodeName, status string) map[string]string {
	details := map[string]string{}
	if nodeID != "" {
		details[AttributeNodeID] = nodeID
	}
	if nodeName != "" {
		details[AttributeNodeName] = nodeName
	}
	if status != "" {
		details[AttributeStatus] = status
	}

	return details
}
