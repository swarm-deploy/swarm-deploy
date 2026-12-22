package messagecontext

import (
	"context"
	"fmt"
	"regexp"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

// MaxReferences is the maximum number of attachments on one message.
const MaxReferences = 8

// LimitRule bounds the number of references on a message.
type LimitRule struct{}

// Name identifies the reference count rule.
func (LimitRule) Name() string { return "limit" }

// Validate rejects snapshots larger than the supported limit.
func (LimitRule) Validate(_ context.Context, contexts []domain.MessageContext) error {
	if len(contexts) > MaxReferences {
		return &ValidationError{Code: "too_many_contexts", Message: "context"}
	}
	return nil
}

// ReferencesRule validates variant-specific identifiers without accessing their source systems.
type ReferencesRule struct{}

// Name identifies the reference field rule.
func (ReferencesRule) Name() string { return "references" }

// Validate checks all fields in reference order.
func (ReferencesRule) Validate(_ context.Context, contexts []domain.MessageContext) error {
	for i, ref := range contexts {
		if field := invalidField(ref); field != "" {
			path := fmt.Sprintf("context[%d].params.%s", i, field)
			if field == "type" {
				path = fmt.Sprintf("context[%d].type", i)
			}
			return &ValidationError{Code: "invalid_" + field, Message: path}
		}
	}
	return nil
}

var (
	dockerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	commitHash = regexp.MustCompile(`^[a-f0-9]{40}$`)
	swarmID    = regexp.MustCompile(`^[a-z0-9]{25}$`)
	// The alert lifecycle and deployment controller issue canonical UUID strings.
	storedID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
)

const maxDockerNameBytes = 255
const maxSecretNameBytes = 64

func validDockerName(name string, maxBytes int) bool {
	return len(name) <= maxBytes && dockerName.MatchString(name)
}

func invalidField(ref domain.MessageContext) string {
	switch params := ref.Params().(type) {
	case domain.StackContextParams:
		return invalidUnless(validDockerName(params.Stack, maxDockerNameBytes), "stack")
	case domain.ServiceContextParams:
		if !validDockerName(params.Stack, maxDockerNameBytes) {
			return "stack"
		}
		return invalidUnless(validDockerName(params.Service, maxDockerNameBytes), "service")
	case domain.DeploymentContextParams:
		if !storedID.MatchString(params.DeploymentID) {
			return "deployment_id"
		}
		return invalidUnless(params.AttemptID == "" || storedID.MatchString(params.AttemptID), "attempt_id")
	case domain.CommitContextParams:
		return invalidUnless(commitHash.MatchString(params.Commit), "commit")
	case domain.AlertContextParams:
		return invalidUnless(storedID.MatchString(params.AlertID), "alert_id")
	case domain.NodeContextParams:
		return invalidUnless(swarmID.MatchString(params.NodeID), "node_id")
	case domain.TaskContextParams:
		return invalidUnless(swarmID.MatchString(params.TaskID), "task_id")
	case domain.SecretContextParams:
		return invalidUnless(validDockerName(params.SecretName, maxSecretNameBytes), "secret_name")
	case domain.NetworkContextParams:
		return invalidUnless(validDockerName(params.NetworkName, maxDockerNameBytes), "network_name")
	case domain.PageContextParams:
		switch params.Page {
		case domain.ContextPageSecrets, domain.ContextPageDeployments, domain.ContextPageCluster,
			domain.ContextPageRealtime, domain.ContextPageEvents:
			return ""
		default:
			return "page"
		}
	default:
		return "type"
	}
}

func invalidUnless(valid bool, field string) string {
	if valid {
		return ""
	}
	return field
}

// DuplicatesRule rejects repeated references with identical typed parameters.
type DuplicatesRule struct{}

// Name identifies the duplicates rule.
func (DuplicatesRule) Name() string { return "duplicates" }

// Validate rejects the first repeated attachment.
func (DuplicatesRule) Validate(_ context.Context, contexts []domain.MessageContext) error {
	seen := make(map[domain.MessageContext]struct{}, len(contexts))
	for i, ref := range contexts {
		if _, ok := seen[ref]; ok {
			return &ValidationError{Code: "duplicate_context", Message: fmt.Sprintf("context[%d]", i)}
		}
		seen[ref] = struct{}{}
	}
	return nil
}
