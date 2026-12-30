package eventnotify

import (
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

// StandardTemplate returns the standard notification template for an event type.
func StandardTemplate(eventType events.TypeName) (string, bool) {
	switch eventType {
	case events.TypeNameDeploySuccess:
		return SuccessTemplate(), true
	case events.TypeNameNodeJoined, events.TypeNameNodeConnected, events.TypeNameNodeDisconnected,
		events.TypeNameNodeLabelsChangeRequested:
		return DefaultTemplate(), true
	case events.TypeNameServiceMissed, events.TypeNameServiceDrifted, events.TypeNameServiceDriftFixed,
		events.TypeNameServicePruned, events.TypeNameServiceReplicasIncreased,
		events.TypeNameServiceReplicasDecreased, events.TypeNameServiceRestarted:
		return DefaultTemplate(), true
	case events.TypeNameServiceCatalogUpdated, events.TypeNameSyncManualStarted, events.TypeNameWebhookReceived,
		events.TypeNameStackOrphaned, events.TypeNameNetworkCreated:
		return DefaultTemplate(), true
	case events.TypeNameSecretCreated, events.TypeNameUserAuthenticated:
		return DefaultTemplate(), true
	case events.TypeNameAssistantPromptInjectionDetected:
		return DefaultTemplate(), true
	case events.TypeNameDeployFailed, events.TypeNameDeployPreparationFailed, events.TypeNameDeployInterrupted,
		events.TypeNameAlertOpened, events.TypeNameAlertResolved, events.TypeNameConfigurationChanged,
		events.TypeNameGitPullFailed, events.TypeNameGitPullSucceeded, events.TypeNameServiceRemovedFromDesired,
		events.TypeNameSyncPaused, events.TypeNameSyncResumed, events.TypeNameSyncPauseExpired,
		events.TypeNameSendNotificationFailed, events.TypeNameMessengerUnavailable, events.TypeNameMessengerAvailable,
		events.TypeNameMessengerMisconfigured, events.TypeNameMessengerDeliverySucceeded:
		return "", false
	default:
		return "", false
	}
}

// ReferencePayloads returns representative notification payloads used for template validation.
func ReferencePayloads(eventType events.TypeName) ([]any, bool) {
	switch eventType {
	case events.TypeNameDeploySuccess:
		return []any{DeploymentSuccessReferencePayload()}, true
	case events.TypeNameNodeJoined:
		return []any{NodeJoinedReferencePayload()}, true
	case events.TypeNameNodeConnected:
		return []any{NodeConnectedReferencePayload()}, true
	case events.TypeNameNodeLabelsChangeRequested:
		value := "eu"
		set := &events.NodeLabelsChangeRequested{
			NodeID: "node-1", Action: events.NodeLabelActionSet, Key: "region", Value: &value, Username: "operator",
		}
		remove := &events.NodeLabelsChangeRequested{
			NodeID: "node-1", Action: events.NodeLabelActionRemove, Key: "region",
		}
		return []any{
			nodeLabelsChangePayload("event-node-label-set", time.Unix(0, 0).UTC(), set),
			nodeLabelsChangePayload("event-node-label-remove", time.Unix(1, 0).UTC(), remove),
		}, true
	case events.TypeNameNodeDisconnected:
		return []any{NodeDisconnectedReferencePayload()}, true
	case events.TypeNameServiceMissed, events.TypeNameServiceDrifted, events.TypeNameServiceDriftFixed,
		events.TypeNameServicePruned, events.TypeNameServiceReplicasIncreased,
		events.TypeNameServiceReplicasDecreased, events.TypeNameServiceRestarted:
		return []any{ServiceReferencePayload(string(eventType))}, true
	case events.TypeNameServiceCatalogUpdated, events.TypeNameSyncManualStarted, events.TypeNameWebhookReceived,
		events.TypeNameStackOrphaned, events.TypeNameNetworkCreated:
		return []any{ReconciliationReferencePayload(string(eventType))}, true
	case events.TypeNameSecretCreated:
		event := &events.SecretCreated{SecretID: "secret-1", SecretName: "db-password", Username: "operator"}
		return []any{secretCreatedPayload("event-secret-created", time.Unix(0, 0).UTC(), event)}, true
	case events.TypeNameUserAuthenticated:
		return []any{SecurityReferencePayload()}, true
	case events.TypeNameAssistantPromptInjectionDetected:
		return []any{AssistantReferencePayload()}, true
	case events.TypeNameDeployFailed, events.TypeNameDeployPreparationFailed, events.TypeNameDeployInterrupted,
		events.TypeNameAlertOpened, events.TypeNameAlertResolved, events.TypeNameConfigurationChanged,
		events.TypeNameGitPullFailed, events.TypeNameGitPullSucceeded, events.TypeNameServiceRemovedFromDesired,
		events.TypeNameSyncPaused, events.TypeNameSyncResumed, events.TypeNameSyncPauseExpired,
		events.TypeNameSendNotificationFailed, events.TypeNameMessengerUnavailable, events.TypeNameMessengerAvailable,
		events.TypeNameMessengerMisconfigured, events.TypeNameMessengerDeliverySucceeded:
		return nil, false
	default:
		return nil, false
	}
}
