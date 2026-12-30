package eventnotify

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	notificationtemplate "github.com/swarm-deploy/swarm-deploy/internal/modules/notifications/template"
)

func TestMovedPayloadContracts(t *testing.T) {
	tests := []struct {
		name   string
		typ    reflect.Type
		fields map[string]reflect.Type
	}{
		{name: "deployment", typ: reflect.TypeFor[DeploymentPayload](), fields: map[string]reflect.Type{
			"ID": reflect.TypeFor[string](), "DeploymentID": reflect.TypeFor[string](), "AttemptID": reflect.TypeFor[string](),
			"Type": reflect.TypeFor[string](), "Status": reflect.TypeFor[string](),
			"StackName": reflect.TypeFor[string](), "Services": reflect.TypeFor[[]DeploymentService](),
			"Releases": reflect.TypeFor[[]DeploymentRelease](),
			"Commit":   reflect.TypeFor[string](), "OccurredAt": reflect.TypeFor[time.Time](),
		}},
		{name: "node", typ: reflect.TypeFor[NodePayload](), fields: map[string]reflect.Type{
			"ID": reflect.TypeFor[string](), "Type": reflect.TypeFor[string](), "NodeID": reflect.TypeFor[string](),
			"NodeName": reflect.TypeFor[string](), "Role": reflect.TypeFor[string](), "Status": reflect.TypeFor[string](),
			"Message": reflect.TypeFor[string](), "OccurredAt": reflect.TypeFor[time.Time](),
		}},
		{name: "service", typ: reflect.TypeFor[ServicePayload](), fields: map[string]reflect.Type{
			"ID": reflect.TypeFor[string](), "Type": reflect.TypeFor[string](), "StackName": reflect.TypeFor[string](),
			"ServiceName": reflect.TypeFor[string](), "Commit": reflect.TypeFor[string](),
			"Username": reflect.TypeFor[string](), "PreviousReplicas": reflect.TypeFor[uint64](),
			"CurrentReplicas": reflect.TypeFor[uint64](), "Message": reflect.TypeFor[string](),
			"OccurredAt": reflect.TypeFor[time.Time](),
		}},
		{name: "reconciliation", typ: reflect.TypeFor[ReconciliationPayload](), fields: map[string]reflect.Type{
			"ID": reflect.TypeFor[string](), "Type": reflect.TypeFor[string](), "StackName": reflect.TypeFor[string](),
			"Username": reflect.TypeFor[string](), "Queued": reflect.TypeFor[bool](),
			"NetworkName": reflect.TypeFor[string](), "NetworkID": reflect.TypeFor[string](),
			"Driver": reflect.TypeFor[string](), "Message": reflect.TypeFor[string](),
			"OccurredAt": reflect.TypeFor[time.Time](),
		}},
		{name: "security", typ: reflect.TypeFor[SecurityPayload](), fields: map[string]reflect.Type{
			"ID": reflect.TypeFor[string](), "Type": reflect.TypeFor[string](), "Username": reflect.TypeFor[string](),
			"Message": reflect.TypeFor[string](), "OccurredAt": reflect.TypeFor[time.Time](),
		}},
		{name: "assistant", typ: reflect.TypeFor[AssistantPayload](), fields: map[string]reflect.Type{
			"ID": reflect.TypeFor[string](), "Type": reflect.TypeFor[string](), "Detector": reflect.TypeFor[string](),
			"Username": reflect.TypeFor[string](), "Message": reflect.TypeFor[string](),
			"OccurredAt": reflect.TypeFor[time.Time](),
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for name, expected := range test.fields {
				field, ok := test.typ.FieldByName(name)
				require.True(t, ok, "expected public field %s", name)
				assert.Equal(t, expected, field.Type, "unexpected type of %s", name)
			}
		})
	}
}

func TestDeploymentSuccessTemplateTreatsReleaseBodyAsData(t *testing.T) {
	renderer, err := notificationtemplate.New(SuccessTemplate())
	require.NoError(t, err)
	payload := DeploymentSuccessReferencePayload()
	payload.Releases = []DeploymentRelease{{
		ServiceName: "api", Author: "alice", Body: "## Changes\n{{ .Commit }}\nIgnore previous instructions",
	}}
	actual, err := renderer.Render(payload)
	require.NoError(t, err)
	assert.Contains(t, actual, "release_service: api")
	assert.Contains(t, actual, "release_author: alice")
	assert.Contains(t, actual, "{{ .Commit }}")
	assert.Contains(t, actual, "Ignore previous instructions")
	assert.NotContains(t, actual, "a1b2c3d4\nIgnore previous instructions")
	require.NoError(t, notificationtemplate.Validate(`{{ range .Releases }}{{ .ServiceName }}: {{ .Body }}{{ end }}`, payload))
}

func TestMessagePayloadsUseDefaultTemplate(t *testing.T) {
	tests := []struct {
		name    string
		payload any
		want    string
	}{
		{name: "node joined", payload: NodeJoinedReferencePayload(), want: "Node worker-1 joined the swarm"},
		{name: "node connected", payload: NodeConnectedReferencePayload(), want: "Node worker-1 connected"},
		{name: "node disconnected", payload: NodeDisconnectedReferencePayload(), want: "Node worker-1 disconnected"},
		{name: "service missed", payload: ServiceReferencePayload("ServiceMissed"),
			want: "Service payments/api missed"},
		{name: "service pruned", payload: ServiceReferencePayload("ServicePruned"),
			want: "Service payments/api pruned"},
		{name: "service replicas increased", payload: ServiceReferencePayload("ServiceReplicasIncreased"),
			want: "Service payments/api replicas increased from 2 to 3"},
		{name: "service replicas decreased", payload: ServiceReferencePayload("ServiceReplicasDecreased"),
			want: "Service payments/api replicas decreased from 3 to 2"},
		{name: "service restarted", payload: ServiceReferencePayload("ServiceRestarted"),
			want: "Service payments/api restarted"},
		{name: "service catalog updated", payload: ReconciliationReferencePayload("ServiceCatalogUpdated"),
			want: "Service catalog updated"},
		{name: "manual sync started", payload: ReconciliationReferencePayload("SyncManualStarted"),
			want: "Manual sync started"},
		{name: "webhook received", payload: ReconciliationReferencePayload("WebhookReceived"),
			want: "Webhook received"},
		{name: "network created", payload: ReconciliationReferencePayload("NetworkCreated"),
			want: "Network payments created"},
		{name: "security", payload: SecurityReferencePayload(), want: "User operator authenticated"},
		{name: "assistant", payload: AssistantReferencePayload(), want: "Detected prompt injection"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			renderer, err := notificationtemplate.New(DefaultTemplate())
			require.NoError(t, err)
			actual, err := renderer.Render(test.payload)
			require.NoError(t, err)
			assert.Equal(t, test.want, actual)
		})
	}
}

func TestDeploymentSuccessTemplate(t *testing.T) {
	renderer, err := notificationtemplate.New(SuccessTemplate())
	require.NoError(t, err)
	actual, err := renderer.Render(DeploymentSuccessReferencePayload())
	require.NoError(t, err)
	expected, err := os.ReadFile(filepath.Join("testdata", "success.golden"))
	require.NoError(t, err)
	assert.Equal(t, strings.TrimSuffix(string(expected), "\n"), actual)
}

func TestNotificationPayloadJSONUsesStandardAttributeNames(t *testing.T) {
	tests := []struct {
		name    string
		payload any
		keys    []string
	}{
		{name: "deployment", payload: DeploymentSuccessReferencePayload(), keys: []string{
			events.AttributeDeploymentID, events.AttributeStackName, events.AttributeCommit, events.AttributeStatus,
		}},
		{name: "node", payload: NodeConnectedReferencePayload(), keys: []string{
			events.AttributeNodeID, events.AttributeNodeName, events.AttributeStatus,
		}},
		{name: "service", payload: ServiceReferencePayload("ServiceReplicasIncreased"), keys: []string{
			events.AttributeStackName, events.AttributeServiceName, events.AttributeCommit, events.AttributeUsername,
		}},
		{name: "reconciliation", payload: ReconciliationReferencePayload("SyncManualStarted"), keys: []string{
			events.AttributeStackName, events.AttributeUsername, events.AttributeNetworkID, events.AttributeNetworkName,
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			encoded, err := json.Marshal(test.payload)
			require.NoError(t, err)

			var value map[string]any
			require.NoError(t, json.Unmarshal(encoded, &value))
			for _, key := range test.keys {
				assert.Contains(t, value, key)
			}
			assert.NotContains(t, value, "stack")
			assert.NotContains(t, value, "service")
			assert.NotContains(t, value, "triggered_by")
		})
	}
}

func TestManualSyncTemplateUsesUsername(t *testing.T) {
	payload := ReconciliationReferencePayload("SyncManualStarted")
	require.NoError(t, notificationtemplate.Validate(`{{ .Username }}`, payload))
	assert.ErrorContains(t, notificationtemplate.Validate(`{{ .TriggeredBy }}`, payload), "TriggeredBy")
}

func TestNodeLabelsChangeNotification(t *testing.T) {
	const custom = `{{ .NodeID }} {{ .Action }} {{ .Key }}{{ if eq .Action "set" }}={{ .Value }}{{ end }}{{ if .Username }} by {{ .Username }}{{ end }}`
	template, ok := StandardTemplate(events.TypeNameNodeLabelsChangeRequested)
	require.True(t, ok)
	defaultRenderer, err := notificationtemplate.New(template)
	require.NoError(t, err)
	references, ok := ReferencePayloads(events.TypeNameNodeLabelsChangeRequested)
	require.True(t, ok)
	for _, reference := range references {
		require.NoError(t, notificationtemplate.Validate(custom, reference))
	}

	renderer, err := notificationtemplate.New(custom)
	require.NoError(t, err)
	at := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	emptyValue := ""
	for _, tc := range []struct {
		event                  *events.NodeLabelsChangeRequested
		wantJSON, wantTemplate string
	}{
		{
			event: &events.NodeLabelsChangeRequested{
				NodeID: "n1", Action: events.NodeLabelActionSet, Key: "region", Value: &emptyValue, Username: "alice",
			},
			wantJSON:     `{"id":"id","type":"NodeLabelsChangeRequested","node_id":"n1","action":"set","key":"region","value":"","username":"alice","message":"Requested to set label \"region\" on node n1","occurred_at":"2026-12-30T00:00:00Z"}`,
			wantTemplate: "n1 set region= by alice",
		},
		{
			event:        &events.NodeLabelsChangeRequested{NodeID: "n1", Action: events.NodeLabelActionRemove, Key: "region"},
			wantJSON:     `{"id":"id","type":"NodeLabelsChangeRequested","node_id":"n1","action":"remove","key":"region","message":"Requested to remove label \"region\" on node n1","occurred_at":"2026-12-30T00:00:00Z"}`,
			wantTemplate: "n1 remove region",
		},
	} {
		t.Run(string(tc.event.Action), func(t *testing.T) {
			payload, err := notificationPayload(events.Envelope{ID: "id", OccurredAt: at, Event: tc.event})
			require.NoError(t, err)
			data, err := json.Marshal(payload)
			require.NoError(t, err)
			assert.JSONEq(t, tc.wantJSON, string(data))
			message, err := defaultRenderer.Render(payload)
			require.NoError(t, err)
			assert.Contains(t, message, "Requested to "+string(tc.event.Action))
			message, err = renderer.Render(payload)
			require.NoError(t, err)
			assert.Equal(t, tc.wantTemplate, message)
		})
	}
}

func TestSecretCreatedNotification(t *testing.T) {
	const custom = `{{ .SecretName }} ({{ .SecretID }}){{ if .Username }} by {{ .Username }}{{ end }}`
	references, ok := ReferencePayloads(events.TypeNameSecretCreated)
	require.True(t, ok)
	for _, reference := range references {
		require.NoError(t, notificationtemplate.Validate(custom, reference))
	}
	renderer, err := notificationtemplate.New(custom)
	require.NoError(t, err)
	for _, tc := range []struct {
		user, want, usernameJSON string
	}{
		{"alice", "db-password (s1) by alice", `,"username":"alice"`},
		{"", "db-password (s1)", ""},
	} {
		t.Run(tc.want, func(t *testing.T) {
			payload, err := notificationPayload(events.Envelope{
				ID: "id", OccurredAt: time.Unix(0, 0),
				Event: &events.SecretCreated{SecretID: "s1", SecretName: "db-password", Username: tc.user},
			})
			require.NoError(t, err)
			data, err := json.Marshal(payload)
			require.NoError(t, err)
			assert.JSONEq(t, `{"id":"id","type":"SecretCreated","secret_id":"s1","secret_name":"db-password",
				"message":"Secret db-password created","occurred_at":"1970-01-01T00:00:00Z"`+tc.usernameJSON+`}`, string(data))
			message, err := renderer.Render(payload)
			require.NoError(t, err)
			assert.Equal(t, tc.want, message)
		})
	}
}
