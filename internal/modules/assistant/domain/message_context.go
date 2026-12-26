package domain

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
)

// MessageContext is one typed reference attached to a user message.
// Each variant is a value so a copied reference cannot share mutable parameters.
type MessageContext struct {
	params ContextParams
}

// ContextParams is the closed set of parameter variants for attached references.
type ContextParams interface {
	contextType() string
}

type contextValue interface {
	ContextParams
	StackContextParams | ServiceContextParams | DeploymentContextParams | CommitContextParams | AlertContextParams |
		NodeContextParams | TaskContextParams | SecretContextParams | NetworkContextParams | PageContextParams
}

// NewMessageContext creates a reference with value semantics.
func NewMessageContext[P contextValue](params P) MessageContext {
	return MessageContext{params: params}
}

// Params returns the typed parameters of the reference.
func (m MessageContext) Params() ContextParams {
	return m.params
}

// StackContextParams contains the parameters of a stack reference.
type StackContextParams struct {
	// Stack is the stack name.
	Stack string `json:"stack"`
}

func (StackContextParams) contextType() string { return "stack" }

// ServiceContextParams contains the parameters of a service reference.
type ServiceContextParams struct {
	// Stack is the stack name.
	Stack string `json:"stack"`
	// Service is the short service name.
	Service string `json:"service"`
}

func (ServiceContextParams) contextType() string { return "service" }

// DeploymentContextParams contains the parameters of a deployment reference.
type DeploymentContextParams struct {
	// DeploymentID identifies the deployment.
	DeploymentID string `json:"deployment_id"`
	// AttemptID identifies a specific attempt when set.
	AttemptID string `json:"attempt_id,omitempty"`
}

func (DeploymentContextParams) contextType() string { return "deployment" }

// CommitContextParams identifies a Git commit.
type CommitContextParams struct {
	// Commit is the full Git object ID.
	Commit string `json:"commit"`
}

func (CommitContextParams) contextType() string { return "commit" }

// AlertContextParams contains the parameters of an alert reference.
type AlertContextParams struct {
	// AlertID identifies the alert.
	AlertID string `json:"alert_id"`
}

func (AlertContextParams) contextType() string { return "alert" }

// NodeContextParams contains the parameters of a node reference.
type NodeContextParams struct {
	// NodeID is the Swarm node ID.
	NodeID string `json:"node_id"`
}

func (NodeContextParams) contextType() string { return "node" }

// TaskContextParams contains the parameters of a task reference.
type TaskContextParams struct {
	// TaskID is the Swarm task ID.
	TaskID string `json:"task_id"`
}

func (TaskContextParams) contextType() string { return "task" }

// SecretContextParams contains the parameters of a secret reference.
type SecretContextParams struct {
	// SecretName is the secret name.
	SecretName string `json:"secret_name"`
}

func (SecretContextParams) contextType() string { return "secret" }

// NetworkContextParams contains the parameters of a network reference.
type NetworkContextParams struct {
	// NetworkName is the network name.
	NetworkName string `json:"network_name"`
}

func (NetworkContextParams) contextType() string { return "network" }

// PageContextParams contains the parameters of a page reference.
type PageContextParams struct {
	// Page identifies a supported application page.
	Page ContextPage `json:"page"`
}

func (PageContextParams) contextType() string { return "page" }

// ContextPage identifies a page supported by the message context contract.
type ContextPage string

const (
	// ContextPageSecrets is the secrets list.
	ContextPageSecrets ContextPage = "secrets"
	// ContextPageDeployments is the deployments list.
	ContextPageDeployments ContextPage = "deployments"
	// ContextPageCluster is the cluster overview.
	ContextPageCluster ContextPage = "cluster"
	// ContextPageRealtime is the realtime view.
	ContextPageRealtime ContextPage = "realtime"
	// ContextPageEvents is the event history.
	ContextPageEvents ContextPage = "events"
)

var errInvalidContextShape = errors.New("invalid message context shape")

// MarshalJSON encodes a reference using the stable type discriminator and its parameters.
func (m MessageContext) MarshalJSON() ([]byte, error) {
	if m.params == nil {
		return nil, errInvalidContextShape
	}
	return json.Marshal(struct {
		Type   string        `json:"type"`
		Params ContextParams `json:"params"`
	}{Type: m.params.contextType(), Params: m.params})
}

// UnmarshalJSON restores the typed reference from a stored turn.
func (m *MessageContext) UnmarshalJSON(data []byte) error {
	var wire struct {
		Type   string         `json:"type"`
		Params jsontext.Value `json:"params"`
	}
	if err := json.Unmarshal(data, &wire, json.RejectUnknownMembers(true)); err != nil {
		return errInvalidContextShape
	}
	if wire.Params.Kind() != '{' {
		return errInvalidContextShape
	}

	var restored MessageContext
	var err error
	switch wire.Type {
	case "stack":
		restored, err = decodeContextParams[StackContextParams](wire.Params)
	case "service":
		restored, err = decodeContextParams[ServiceContextParams](wire.Params)
	case "deployment":
		restored, err = decodeContextParams[DeploymentContextParams](wire.Params)
	case "commit":
		restored, err = decodeContextParams[CommitContextParams](wire.Params)
	case "alert":
		restored, err = decodeContextParams[AlertContextParams](wire.Params)
	case "node":
		restored, err = decodeContextParams[NodeContextParams](wire.Params)
	case "task":
		restored, err = decodeContextParams[TaskContextParams](wire.Params)
	case "secret":
		restored, err = decodeContextParams[SecretContextParams](wire.Params)
	case "network":
		restored, err = decodeContextParams[NetworkContextParams](wire.Params)
	case "page":
		restored, err = decodeContextParams[PageContextParams](wire.Params)
	default:
		return errInvalidContextShape
	}
	if err != nil {
		return err
	}
	*m = restored
	return nil
}

func decodeContextParams[P contextValue](data jsontext.Value) (MessageContext, error) {
	var params P
	if err := json.Unmarshal(data, &params, json.RejectUnknownMembers(true)); err != nil {
		return MessageContext{}, errInvalidContextShape
	}
	return NewMessageContext(params), nil
}
