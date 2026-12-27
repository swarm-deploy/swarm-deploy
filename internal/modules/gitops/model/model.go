package model

import (
	"maps"
	"time"
)

type Service struct {
	// Image is the deployed image reference for the service.
	Image string `json:"image"`
	// DesiredDigest identifies the latest effective desired state observed by GitOps.
	DesiredDigest string `json:"desired_digest,omitempty"`
	// DesiredCommit is the Git revision where GitOps last observed DesiredDigest change.
	DesiredCommit string `json:"desired_commit,omitempty"`
	// AppliedDigest identifies the last successfully deployed effective service state.
	AppliedDigest string `json:"applied_digest,omitempty"`
	// AppliedCommit is the desired revision captured by that successful Attempt.
	AppliedCommit string `json:"applied_commit,omitempty"`
	// ApplyPending retains an unconfirmed desired transition, including a revert
	// to AppliedDigest after a failed or interrupted apply may have changed Swarm.
	ApplyPending bool `json:"apply_pending,omitzero"`
	// SyncStatus is the latest deployment status for the service.
	SyncStatus SyncStatus `json:"sync_status"`

	SyncError string `json:"sync_error"`
	// SelfHealPending retains a remediation until execution-owned convergence is verified.
	SelfHealPending bool `json:"self_heal_pending,omitzero"`

	// SyncAt is the timestamp of the latest service deployment attempt.
	SyncAt time.Time `json:"last_sync_at"`
}

type Stack struct {
	// ID distinguishes successive instances of the same stack.
	ID string `json:"id,omitempty"`
	// Accepted identifies the Git source that last included this stack.
	Accepted string `json:"accepted,omitempty"`
	// DriftedServices tracks verified drift episodes independently of deployment status.
	DriftedServices map[string]bool `json:"drifted_services,omitempty"`
	// SourceDigest is the digest of the source compose file used for deployment.
	SourceDigest string `json:"source_digest"`
	// LastCommit is the git commit hash that triggered the latest stack deployment.
	LastCommit string `json:"last_commit"`
	// Status contains aggregated deployment counters for stack services.
	Status StackStatus `json:"status"`
	// LastError contains the latest reconciliation error code for the stack.
	LastError string `json:"last_error"`
	// LastDeployAt is the timestamp of the latest stack deployment attempt.
	LastDeployAt time.Time `json:"last_deploy_at"`
	// StateUpdatedAt prevents delayed deployment events from overwriting newer reconciliation results.
	StateUpdatedAt time.Time `json:"state_updated_at,omitempty"`
	// Services stores per-service deployment state for the stack.
	Services map[string]Service `json:"services"`
}

type Network struct {
	// Driver is a Docker network driver from desired network specification.
	Driver string `json:"driver"`
	// LastCommit is the git commit hash that triggered the latest network reconciliation.
	LastCommit string `json:"last_commit"`
	// LastStatus is the latest reconciliation status for the network.
	LastStatus string `json:"last_status"`
	// LastError contains the latest reconciliation error message for the network.
	LastError string `json:"last_error"`
	// LastSyncAt is the timestamp of the latest network reconciliation attempt.
	LastSyncAt time.Time `json:"last_sync_at"`
}

type Runtime struct {
	// GitAccess is the last confirmed remote access observation, independently of local checkout failures.
	GitAccess *GitAccess `json:"git_access,omitempty"`
	// GitPullFailure records the repository whose latest pull attempt failed.
	// It is cleared atomically with publication of the recovery event.
	GitPullFailure *GitPullFailure `json:"git_pull_failure,omitempty"`
	// LastPollAt is the timestamp of the latest Git pull attempt.
	LastPollAt time.Time `json:"last_poll_at"`
	// LastPollResult stores the outcome of the latest Git pull attempt.
	LastPollResult string `json:"last_poll_result"`
	// LastPollError contains the latest Git pull error message.
	LastPollError string `json:"last_poll_error"`

	// LastSyncAt is the timestamp of the latest Sync attempt.
	LastSyncAt time.Time `json:"last_sync_at"`
	// LastSyncReason describes why the latest Sync was triggered.
	LastSyncReason string `json:"last_sync_reason"`
	// LastSyncResult stores the outcome of the latest Sync attempt.
	LastSyncResult string `json:"last_sync_result"`
	// LastSyncError contains the latest Sync error message.
	LastSyncError string `json:"last_sync_error"`
	// GitRevision is the latest git revision dispatched to the stack queue. Failed Sync runs keep it.
	GitRevision string `json:"git_revision"`
	// Stacks stores deployment state keyed by stack name.
	Stacks map[string]Stack `json:"stacks"`
	// OrphanedServices protects retained Docker IDs by stack and short service name.
	OrphanedServices map[string]map[string]string `json:"orphaned_services,omitempty"`
	// Networks stores network reconciliation state keyed by network name.
	Networks map[string]Network `json:"networks"`
}

// GitAccess records remote access for a credential-free repository identity.
// A missing record means no trustworthy observation has been persisted yet.
type GitAccess struct {
	// Repository identifies the configured remote without credentials.
	Repository string `json:"repository"`
	// Available records whether access to the remote succeeded.
	Available bool `json:"available"`
}

// GitPullFailure is the persisted transition state used to detect recovery after restart.
type GitPullFailure struct {
	// Repository is the credential-free repository identifier.
	Repository string `json:"repository"`
}

func (r *Runtime) Clone() Runtime {
	cloned := *r
	if r.GitAccess != nil {
		access := *r.GitAccess
		cloned.GitAccess = &access
	}
	if r.GitPullFailure != nil {
		failure := *r.GitPullFailure
		cloned.GitPullFailure = &failure
	}
	cloned.OrphanedServices = maps.Clone(r.OrphanedServices)
	for stack, ids := range r.OrphanedServices {
		cloned.OrphanedServices[stack] = maps.Clone(ids)
	}
	cloned.Stacks = map[string]Stack{}

	for stackName, stack := range r.Stacks {
		stackCopy := stack
		stackCopy.DriftedServices = maps.Clone(stack.DriftedServices)
		stackCopy.Services = map[string]Service{}
		for serviceName, service := range stack.Services {
			stackCopy.Services[serviceName] = service
		}
		cloned.Stacks[stackName] = stackCopy
	}
	cloned.Networks = map[string]Network{}
	for networkName, network := range r.Networks {
		cloned.Networks[networkName] = network
	}

	return cloned
}

// PreserveService keeps an orphan outside pruning without mutating its Swarm spec.
func (r *Runtime) PreserveService(stack, service, id string) {
	if r.OrphanedServices == nil {
		r.OrphanedServices = make(map[string]map[string]string)
	}
	if r.OrphanedServices[stack] == nil {
		r.OrphanedServices[stack] = make(map[string]string)
	}
	r.OrphanedServices[stack][service] = id
}

// RecordStack releases protection only after the new instance has applied the service.
func (r *Runtime) RecordStack(name string, stack Stack) {
	r.Stacks[name] = stack
	ids := r.OrphanedServices[name]
	for service := range ids {
		if stack.Services[service].AppliedDigest != "" {
			delete(ids, service)
		}
	}
	if len(ids) == 0 {
		delete(r.OrphanedServices, name)
	}
}

func (r *Runtime) Stack(stackName string) (Stack, bool) {
	stackState, exists := r.Stacks[stackName]
	return stackState, exists
}

func (s *Stack) ServiceSyncStatus(serviceName string) SyncStatus {
	if s == nil {
		return SyncStatusUnspecified
	}

	srv, ok := s.Services[serviceName]
	if !ok {
		return SyncStatusUnspecified
	}

	return srv.SyncStatus
}

// AcceptStacks returns only names lost from the same source. Legacy deployment
// records have no marker and cannot establish previous membership.
func (r *Runtime) AcceptStacks(active map[string]bool, source string) []string {
	var orphaned []string
	for name, stack := range r.Stacks {
		if active[name] || stack.Accepted == "" {
			continue
		}
		if stack.Accepted == source {
			orphaned = append(orphaned, name)
		}
		stack.Accepted = ""
		r.Stacks[name] = stack
	}
	for name := range active {
		stack := r.Stacks[name]
		stack.Accepted = source
		r.Stacks[name] = stack
	}
	return orphaned
}
