// Package codec defines the explicitly allowlisted, versioned durable event format.
package codec

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
)

// Version identifies this durable payload schema.
const Version = 1

type stackOrphanedPayload struct {
	Stack    string `json:"stack"`
	Revision string `json:"revision"`
}

type secretCreatedPayload struct {
	SecretID   string `json:"secret_id"`
	SecretName string `json:"secret_name"`
	Username   string `json:"username,omitempty"`
}

type nodeLabelsChangeRequestedPayload struct {
	NodeID   string                 `json:"node_id"`
	Action   events.NodeLabelAction `json:"action"`
	Key      string                 `json:"key"`
	Value    *string                `json:"value,omitzero"`
	Username string                 `json:"username,omitempty"`
}

// Encode copies approved fields only. It never marshals Event, Details, errors,
// logs, prompts, environment or Compose definitions.
//
//nolint:funlen // Keep the durable event routing and unsupported-type check together.
func Encode(event events.Event) ([]byte, error) {
	if event == nil || (reflect.ValueOf(event).Kind() == reflect.Pointer && reflect.ValueOf(event).IsNil()) {
		return nil, errors.New("cannot encode a nil event")
	}
	if payload, internal, err := encodeInternal(event); internal {
		return payload, err
	}
	if payload, serviceReference, err := encodeServiceReference(event); serviceReference {
		return payload, err
	}
	if payload, pause, err := encodeSyncPauseContract(event); pause {
		return payload, err
	}
	switch e := event.(type) {
	case *events.StackOrphaned:
		return json.Marshal(stackOrphanedPayload{Stack: e.StackName, Revision: e.Revision})
	case *events.ConfigurationChanged:
		return encodeConfigurationChanged(e)
	case *events.ServiceCatalogUpdated:
		// Empty Stack is the version-compatible full-catalog refresh signal.
		return json.Marshal(servicePayload{Stack: e.StackName})
	case *events.DeploySuccess:
		return encodeDeployment(e.DeployEvent)
	case *events.DeployFailed:
		return encodeDeploymentFailure(e.StackName, e.Commit, e.DeploymentID, e.AttemptID, e.ErrorCode, e.Stage,
			e.Error, e.Services)
	case *events.DeployPreparationFailed:
		return encodeDeploymentFailure(e.StackName, e.Commit, "", "", e.ErrorCode, e.Stage,
			e.Error, e.Services)
	case *events.DeployInterrupted:
		return encodeDeploymentFailure(e.StackName, e.Commit, e.DeploymentID, e.AttemptID, e.Reason, e.Stage,
			e.Error, e.Services)
	case *events.NodeLabelsChangeRequested:
		return json.Marshal(nodeLabelsChangeRequestedPayload{
			NodeID: e.NodeID, Action: e.Action, Key: e.Key, Value: e.Value, Username: e.Username,
		})
	case *events.NodeJoined:
		return json.Marshal(nodePayload{ID: e.NodeID, Name: e.NodeName, Role: e.Role})
	case *events.NodeConnected:
		return json.Marshal(nodePayload{ID: e.NodeID, Name: e.NodeName, Status: e.Status})
	case *events.NodeDisconnected:
		return json.Marshal(nodePayload{
			ID: e.NodeID, Name: e.NodeName, Status: e.Status, StatusMessage: e.StatusMessage,
		})
	case *events.ServiceReplicasIncreased:
		return json.Marshal(servicePayload{
			Stack: e.StackName, Name: e.ServiceName, Username: e.Username,
			Previous: e.PreviousReplicas, Current: e.CurrentReplicas,
		})
	case *events.ServiceReplicasDecreased:
		return json.Marshal(servicePayload{
			Stack: e.StackName, Name: e.ServiceName, Username: e.Username,
			Previous: e.PreviousReplicas, Current: e.CurrentReplicas,
		})
	case *events.ServiceRestarted:
		return json.Marshal(servicePayload{Stack: e.StackName, Name: e.ServiceName, Username: e.Username})
	case *events.SecretCreated:
		return json.Marshal(secretCreatedPayload{SecretID: e.SecretID, SecretName: e.SecretName, Username: e.Username})
	case *events.NetworkCreated:
		return json.Marshal(networkPayload{ID: e.NetworkID, Name: e.NetworkName, Driver: e.Driver})
	case *events.SyncManualStarted:
		return json.Marshal(userPayload{Username: e.Username})
	case *events.UserAuthenticated:
		return json.Marshal(userPayload{Username: e.Username})
	case *events.WebhookReceived:
		return json.Marshal(webhookPayload{Queued: e.Queued})
	case *events.AssistantPromptInjectionDetected:
		return json.Marshal(userPayload{Username: e.Username, Detector: e.Detector})
	case *events.SendNotificationFailed:
		return json.Marshal(notificationPayload{EventType: e.EventType, Destination: e.Destination, Channel: e.Channel})
	default:
		return nil, fmt.Errorf("unsupported persistent event %T", event)
	}
}

func encodeSyncPauseContract(event events.Event) ([]byte, bool, error) {
	switch value := event.(type) {
	case *events.SyncPaused:
		payload, err := encodeSyncPause(value.SyncPauseEvent, value.Username)
		return payload, true, err
	case *events.SyncResumed:
		payload, err := encodeSyncPause(value.SyncPauseEvent, value.Username)
		return payload, true, err
	case *events.SyncPauseExpired:
		payload, err := encodeSyncPause(value.SyncPauseEvent, "")
		return payload, true, err
	default:
		return nil, false, nil
	}
}

// Decode rejects unsupported schema versions and types without losing the delivery.
//
//nolint:funlen // Keep the durable event routing and unsupported-type check together.
func Decode(typ events.TypeName, version int, payload []byte) (events.Event, error) {
	if version != Version {
		return nil, fmt.Errorf("unsupported event schema version %d", version)
	}
	if isDeploymentFailureType(typ) {
		return decodeDeploymentFailure(typ, payload)
	}
	if isMessengerObservationType(typ) {
		return decodeMessengerEvent(typ, payload)
	}
	if event, serviceReference, err := decodeServiceReference(typ, payload); serviceReference {
		return event, err
	}
	switch typ { //nolint:exhaustive // Failure events are decoded by decodeDeploymentFailure above.
	case events.TypeNameSyncPaused, events.TypeNameSyncResumed, events.TypeNameSyncPauseExpired:
		return decodeSyncPause(typ, payload)
	case events.TypeNameStackOrphaned:
		return decodeAs(payload, func(p stackOrphanedPayload) events.Event {
			return &events.StackOrphaned{StackName: p.Stack, Revision: p.Revision}
		})
	case events.TypeNameConfigurationChanged:
		return decodeConfigurationChanged(payload)
	case events.TypeNameGitPullFailed:
		return decodeGitPullFailed(payload)
	case events.TypeNameGitPullSucceeded:
		return decodeGitPullSucceeded(payload)
	case events.TypeNameAlertOpened:
		return decodeAs(payload, func(p alertOpenedPayload) events.Event {
			return &events.AlertOpened{Alert: p.Alert.snapshot(), Recipients: p.Recipients}
		})
	case events.TypeNameAlertResolved:
		return decodeAs(payload, func(p alertResolvedPayload) events.Event {
			return &events.AlertResolved{Alert: p.Alert.snapshot(), Recipients: p.Recipients}
		})
	case events.TypeNameServiceCatalogUpdated:
		return decodeAs(payload, func(p servicePayload) events.Event {
			return &events.ServiceCatalogUpdated{StackName: p.Stack}
		})
	case events.TypeNameDeploySuccess:
		return decodeAs(payload, func(p deployPayload) events.Event {
			return &events.DeploySuccess{DeployEvent: p.deployment()}
		})
	case events.TypeNameNodeLabelsChangeRequested:
		return decodeAs(payload, func(p nodeLabelsChangeRequestedPayload) events.Event {
			return &events.NodeLabelsChangeRequested{
				NodeID: p.NodeID, Action: p.Action, Key: p.Key, Value: p.Value, Username: p.Username,
			}
		})
	case events.TypeNameNodeJoined:
		return decodeAs(payload, func(p nodePayload) events.Event {
			return &events.NodeJoined{NodeID: p.ID, NodeName: p.Name, Role: p.Role}
		})
	case events.TypeNameNodeConnected:
		return decodeAs(payload, func(p nodePayload) events.Event {
			return &events.NodeConnected{NodeID: p.ID, NodeName: p.Name, Status: p.Status}
		})
	case events.TypeNameNodeDisconnected:
		return decodeAs(payload, func(p nodePayload) events.Event {
			return &events.NodeDisconnected{
				NodeID: p.ID, NodeName: p.Name, Status: p.Status, StatusMessage: p.StatusMessage,
			}
		})
	case events.TypeNameServiceReplicasIncreased:
		return decodeAs(payload, func(p servicePayload) events.Event {
			return &events.ServiceReplicasIncreased{
				StackName: p.Stack, ServiceName: p.Name, Username: p.Username,
				PreviousReplicas: p.Previous, CurrentReplicas: p.Current,
			}
		})
	case events.TypeNameServiceReplicasDecreased:
		return decodeAs(payload, func(p servicePayload) events.Event {
			return &events.ServiceReplicasDecreased{
				StackName: p.Stack, ServiceName: p.Name, Username: p.Username,
				PreviousReplicas: p.Previous, CurrentReplicas: p.Current,
			}
		})
	case events.TypeNameServiceRestarted:
		return decodeAs(payload, func(p servicePayload) events.Event {
			return &events.ServiceRestarted{StackName: p.Stack, ServiceName: p.Name, Username: p.Username}
		})
	case events.TypeNameSecretCreated:
		return decodeAs(payload, func(p secretCreatedPayload) events.Event {
			return &events.SecretCreated{SecretID: p.SecretID, SecretName: p.SecretName, Username: p.Username}
		})
	case events.TypeNameNetworkCreated:
		return decodeAs(payload, func(p networkPayload) events.Event {
			return &events.NetworkCreated{NetworkID: p.ID, NetworkName: p.Name, Driver: p.Driver}
		})
	case events.TypeNameSyncManualStarted:
		return decodeAs(payload, func(p userPayload) events.Event {
			return &events.SyncManualStarted{Username: p.Username}
		})
	case events.TypeNameUserAuthenticated:
		return decodeAs(payload, func(p userPayload) events.Event { return &events.UserAuthenticated{Username: p.Username} })
	case events.TypeNameWebhookReceived:
		return decodeAs(payload, func(p webhookPayload) events.Event { return &events.WebhookReceived{Queued: p.Queued} })
	case events.TypeNameAssistantPromptInjectionDetected:
		return decodeAs(payload, func(p userPayload) events.Event {
			return &events.AssistantPromptInjectionDetected{Username: p.Username, Detector: p.Detector}
		})
	case events.TypeNameSendNotificationFailed:
		return decodeAs(payload, func(p notificationPayload) events.Event {
			return &events.SendNotificationFailed{EventType: p.EventType, Destination: p.Destination, Channel: p.Channel}
		})
	default:
		return nil, fmt.Errorf("unsupported persistent event type %q", typ)
	}
}

func encodeServiceReference(event events.Event) ([]byte, bool, error) {
	var payload servicePayload
	switch e := event.(type) {
	case *events.ServiceMissed:
		payload = servicePayload{Stack: e.StackName, Name: e.ServiceName, Commit: e.Commit, Resolved: e.Resolved}
	case *events.ServiceDrifted:
		payload = servicePayload{
			Stack: e.StackName, Name: e.ServiceName, Commit: e.Commit, Reason: e.Reason, Resolved: e.Resolved,
		}
	case *events.ServiceDriftFixed:
		payload = servicePayload{Stack: e.StackName, Name: e.ServiceName, Commit: e.Commit}
	case *events.ServiceRemovedFromDesired:
		payload = servicePayload{Stack: e.StackName, Name: e.ServiceName, Commit: e.Commit}
	case *events.ServicePruned:
		payload = servicePayload{Stack: e.StackName, Name: e.ServiceName, Commit: e.Commit}
	default:
		return nil, false, nil
	}

	encoded, err := json.Marshal(payload)
	return encoded, true, err
}

func decodeServiceReference(typ events.TypeName, payload []byte) (events.Event, bool, error) {
	var constructor func(servicePayload) events.Event
	switch typ { //nolint:exhaustive // This helper handles only simple service-reference payloads.
	case events.TypeNameServiceMissed:
		constructor = func(p servicePayload) events.Event {
			return &events.ServiceMissed{
				StackName: p.Stack, ServiceName: p.Name, Commit: p.Commit, Resolved: p.Resolved,
			}
		}
	case events.TypeNameServiceDrifted:
		constructor = func(p servicePayload) events.Event {
			return &events.ServiceDrifted{
				StackName: p.Stack, ServiceName: p.Name, Commit: p.Commit, Reason: p.Reason, Resolved: p.Resolved,
			}
		}
	case events.TypeNameServiceDriftFixed:
		constructor = func(p servicePayload) events.Event {
			return &events.ServiceDriftFixed{StackName: p.Stack, ServiceName: p.Name, Commit: p.Commit}
		}
	case events.TypeNameServiceRemovedFromDesired:
		constructor = func(p servicePayload) events.Event {
			return &events.ServiceRemovedFromDesired{StackName: p.Stack, ServiceName: p.Name, Commit: p.Commit}
		}
	case events.TypeNameServicePruned:
		constructor = func(p servicePayload) events.Event {
			return &events.ServicePruned{StackName: p.Stack, ServiceName: p.Name, Commit: p.Commit}
		}
	default:
		return nil, false, nil
	}

	event, err := decodeAs(payload, constructor)
	return event, true, err
}

func isDeploymentFailureType(typ events.TypeName) bool {
	return typ == events.TypeNameDeployFailed ||
		typ == events.TypeNameDeployPreparationFailed ||
		typ == events.TypeNameDeployInterrupted
}

func decodeDeploymentFailure(typ events.TypeName, payload []byte) (events.Event, error) {
	return decodeAs(payload, func(p deploymentFailurePayload) events.Event {
		diagnostic := p.failure()
		switch typ { //nolint:exhaustive // isDeploymentFailureType restricts this helper to these event types.
		case events.TypeNameDeployFailed:
			return &events.DeployFailed{
				DeployEvent: events.DeployEvent{
					DeploymentID: p.DeploymentID, AttemptID: p.AttemptID,
					StackName: p.Stack, Commit: p.Commit, Services: p.services(),
				},
				Error: diagnostic, ErrorCode: p.Code, Stage: p.Stage,
			}
		case events.TypeNameDeployPreparationFailed:
			return &events.DeployPreparationFailed{
				StackName: p.Stack, Commit: p.Commit, Services: p.services(), ErrorCode: p.Code,
				Error: diagnostic, Stage: p.Stage,
			}
		default:
			return &events.DeployInterrupted{
				DeploymentID: p.DeploymentID, AttemptID: p.AttemptID, StackName: p.Stack, Commit: p.Commit,
				Services: p.services(), Reason: p.Code, Error: diagnostic, Stage: p.Stage,
			}
		}
	})
}

func decodeAs[T any](payload []byte, event func(T) events.Event) (events.Event, error) {
	var value T
	if err := decode(payload, &value); err != nil {
		return nil, err
	}
	return event(value), nil
}

func decode(payload []byte, target any) error {
	if trimmed := bytes.TrimSpace(payload); len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("event payload must be an object")
	}
	return json.Unmarshal(payload, target, json.RejectUnknownMembers(true))
}

type deployPayload struct {
	// DeploymentID references safe input in the deployment repository.
	DeploymentID string `json:"deployment_id,omitempty"`
	// AttemptID identifies the execution that produced the event.
	AttemptID string `json:"attempt_id,omitempty"`
	// Stack identifies the stack.
	Stack string `json:"stack"`
	// Commit identifies the source revision.
	Commit string `json:"commit"`
	// Services contains only service names and images.
	Services []servicePayload `json:"services"`
}

type deploymentFailurePayload struct {
	// DeploymentID is absent for preparation failures before an attempt exists.
	DeploymentID string `json:"deployment_id,omitempty"`
	// AttemptID is absent only for failures before an execution exists.
	AttemptID string `json:"attempt_id,omitempty"`
	// Stack identifies the affected stack.
	Stack string `json:"stack"`
	// Commit identifies the source revision.
	Commit string `json:"commit"`
	// Code is the failure category or interruption reason.
	Code string `json:"code"`
	// Stage identifies the failing pipeline stage.
	Stage string `json:"stage,omitempty"`
	// Diagnostic contains bounded secret-masked technical context.
	Diagnostic string `json:"diagnostic,omitempty"`
	// Causes contains the typed diagnostic causes.
	Causes []faults.Cause `json:"causes,omitempty"`
	// FaultCode is read from legacy payloads.
	FaultCode faults.Code `json:"fault_code,omitempty"`
	// FaultSummary is read from legacy payloads.
	FaultSummary string `json:"fault_summary,omitempty"`
	// Temporary preserves the classification of untyped errors and legacy payloads.
	Temporary *bool `json:"temporary,omitempty"`
	// Services contains only service names and images.
	Services []servicePayload `json:"services"`
}

func (p deploymentFailurePayload) failure() error {
	temporary := p.Temporary != nil && *p.Temporary
	causes := p.Causes
	if len(causes) == 0 && p.FaultCode != "" {
		causes = []faults.Cause{{Code: p.FaultCode, Summary: p.FaultSummary, Temporary: temporary}}
	}
	return faults.NewSafeErrorWithCauses(p.Diagnostic, temporary, causes)
}

func (p deploymentFailurePayload) services() []compose.Service {
	result := make([]compose.Service, 0, len(p.Services))
	for _, service := range p.Services {
		result = append(result, compose.Service{Name: service.Name, Image: service.Image})
	}
	return result
}

func encodeDeploymentFailure(
	stack, commit, deploymentID, attemptID, code, stage string, diagnostic error,
	services []compose.Service,
) ([]byte, error) {
	payload := deploymentFailurePayload{
		DeploymentID: deploymentID, AttemptID: attemptID, Stack: stack, Commit: commit, Code: code, Stage: stage,
		Services: make([]servicePayload, 0, len(services)),
	}
	safe := faults.SafeError(diagnostic)
	payload.Causes = faults.Causes(safe)
	if safe != nil {
		payload.Diagnostic = safe.Error()
	}
	if len(payload.Causes) == 0 {
		classified, ok := safe.(faults.Error)
		temporary := ok && classified.Temporary()
		payload.Temporary = &temporary
	}
	for _, service := range services {
		payload.Services = append(payload.Services, servicePayload{Name: service.Name, Image: service.Image})
	}
	// Diagnostics may contain invalid UTF-8, including a rune split by byte truncation.
	return json.Marshal(payload, jsontext.AllowInvalidUTF8(true))
}

func (p deployPayload) deployment() events.DeployEvent {
	event := events.DeployEvent{DeploymentID: p.DeploymentID, AttemptID: p.AttemptID,
		StackName: p.Stack, Commit: p.Commit}
	for _, service := range p.Services {
		event.Services = append(event.Services, compose.Service{Name: service.Name, Image: service.Image})
	}
	return event
}

func encodeDeployment(event events.DeployEvent) ([]byte, error) {
	p := deployPayload{DeploymentID: event.DeploymentID, AttemptID: event.AttemptID,
		Stack: event.StackName, Commit: event.Commit}
	for _, service := range event.Services {
		p.Services = append(p.Services, servicePayload{Name: service.Name, Image: service.Image})
	}
	return json.Marshal(p, json.FormatNilSliceAsNull(true))
}

type servicePayload struct {
	// Stack identifies the stack.
	Stack string `json:"stack"`
	// Name identifies the service.
	Name string `json:"name"`
	// Image is the image reference, without environment or runtime configuration.
	Image string `json:"image"`
	// Commit identifies the revision.
	Commit string `json:"commit"`
	// Reason describes service drift when applicable.
	Reason string `json:"reason,omitempty"`
	// Resolved reports same-reconciliation recovery for drift detection events.
	Resolved bool `json:"resolved,omitzero"`
	// Username identifies the initiating user.
	Username string `json:"username"`
	// Previous is the former replica count.
	Previous uint64 `json:"previous"`
	// Current is the requested replica count.
	Current uint64 `json:"current"`
}

type nodePayload struct {
	// ID identifies the node.
	ID string `json:"id"`
	// Name is the hostname.
	Name string `json:"name"`
	// Role is the Swarm role.
	Role string `json:"role"`
	// Status is the observed state.
	Status string `json:"status"`
	// StatusMessage is the optional Swarm message for a disconnection.
	StatusMessage string `json:"status_message,omitempty"`
}

type networkPayload struct {
	// ID identifies the network.
	ID string `json:"id"`
	// Name identifies the network.
	Name string `json:"name"`
	// Driver is the network driver.
	Driver string `json:"driver"`
}

type userPayload struct {
	// Username identifies the initiating user.
	Username string `json:"username"`
	// Detector identifies the detector without persisting its input.
	Detector events.AssistantPromptInjectionDetector `json:"detector"`
}

type webhookPayload struct {
	// Queued records whether reconciliation was scheduled.
	Queued bool `json:"queued"`
}

type notificationPayload struct {
	// EventType identifies the source event.
	EventType events.Type `json:"event_type"`
	// Destination is the notifier kind.
	Destination string `json:"destination"`
	// Channel is the configured channel name.
	Channel string `json:"channel"`
}
