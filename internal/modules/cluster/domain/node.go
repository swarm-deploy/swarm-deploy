package domain

// ManagerStatus is a manager role/reachability projection.
type ManagerStatus string

const (
	// ManagerStatusWorker is used for worker nodes.
	ManagerStatusWorker ManagerStatus = "worker"
	// ManagerStatusLeader is used for manager leader node.
	ManagerStatusLeader ManagerStatus = "leader"
	// ManagerStatusManager is used for manager without explicit reachability.
	ManagerStatusManager ManagerStatus = "manager"
	// ManagerStatusReachable is used for reachable manager node.
	ManagerStatusReachable ManagerStatus = "reachable"
	// ManagerStatusUnreachable is used for unreachable manager node.
	ManagerStatusUnreachable ManagerStatus = "unreachable"
)

// Node is the last persisted observation of a Docker Swarm node.
type Node struct {
	// ID is a unique Docker Swarm node identifier.
	ID string `json:"id"`
	// Hostname is a node hostname reported by Docker.
	Hostname string `json:"hostname"`
	// Status is a current node runtime state.
	Status string `json:"status"`
	// StatusMessage is the Swarm manager's explanation of the current status.
	StatusMessage string `json:"status_message,omitempty"`
	// Availability is a desired scheduling availability.
	Availability string `json:"availability"`
	// ManagerStatus is a manager role/reachability projection.
	ManagerStatus ManagerStatus `json:"manager_status"`
	// EngineVersion is a Docker engine version on node.
	EngineVersion string `json:"engine_version"`
	// Plugins groups the last reported driver names by Docker plugin type.
	Plugins map[string][]string `json:"plugins,omitempty"`
	// PlatformOS is the node operating system reported by Docker.
	PlatformOS string `json:"platform_os"`
	// PlatformArchitecture is the node architecture reported by Docker.
	PlatformArchitecture string `json:"platform_architecture"`
	// Addr is a node address from node status.
	Addr string `json:"addr"`
	// CPUNano is total CPU capacity in nano-CPU units.
	CPUNano int64 `json:"cpu_nano"`
	// MemoryBytes is total memory capacity in bytes.
	MemoryBytes int64 `json:"memory_bytes"`
	// Labels contains custom Docker node labels.
	Labels map[string]string `json:"labels"`
}
