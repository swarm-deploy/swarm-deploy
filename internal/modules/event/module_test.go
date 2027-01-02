package event

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/codec"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	eventbus "github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/history"
	eventmetrics "github.com/swarm-deploy/swarm-deploy/internal/modules/event/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

func TestHistoryAndMetricsKeepIndependentPolicies(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	bus := eventbus.NewOutboxDispatcher(outbox.New(db))
	hist, err := history.NewSQLStore(db, 100)
	require.NoError(t, err)
	group := metrics.NewGroup(metrics.CreateGroupParams{Namespace: "test"})
	registry := prometheus.NewRegistry()
	require.NoError(t, registry.Register(group))
	require.NoError(t, dispatcher.SubscribeMany(bus, projectionEventTypes(), "event-history", hist))
	require.NoError(t, dispatcher.SubscribeMany(bus, projectionEventTypes(), "event-metrics", eventmetrics.NewSubscriber(group.Events)))
	emptyValue := ""
	for _, event := range []events.Event{
		&events.SecretCreated{SecretID: "s1", SecretName: "db-password", Username: "alice"},
		&events.NodeJoined{NodeID: "n1"},
		&events.NodeDisconnected{NodeID: "n2", NodeName: "worker-2", Status: "down", StatusMessage: "heartbeat failure"},
		&events.NodeLabelsChangeRequested{
			NodeID: "n1", Action: events.NodeLabelActionSet, Key: "region", Value: &emptyValue, Username: "alice",
		},
		&events.NodeLabelsChangeRequested{NodeID: "n1", Action: events.NodeLabelActionRemove, Key: "region"},
		&events.ServicePruned{StackName: "stack", ServiceName: "old"}, &events.ConfigurationChanged{},
		&events.ServiceRemovedFromDesired{StackName: "stack", ServiceName: "desired-old"},
	} {
		require.NoError(t, bus.Publish(t.Context(), event))
	}
	for {
		handled, processErr := bus.ProcessNext(t.Context())
		require.NoError(t, processErr)
		if !handled {
			break
		}
	}
	entries, err := hist.Read(t.Context())
	require.NoError(t, err)
	var historyTypes []events.TypeName
	var nodeLabelDetails []map[string]string
	for _, entry := range entries {
		historyTypes = append(historyTypes, entry.Type.Name())
		if entry.Type.Name() == events.TypeNameNodeDisconnected {
			assert.Equal(t, "Node worker-2 disconnected: heartbeat failure", entry.Message)
			assert.Equal(t, map[string]string{
				"node_id": "n2", "node_name": "worker-2", "status": "down", "status_message": "heartbeat failure",
			}, entry.Details)
		}
		if entry.Type.Name() == events.TypeNameSecretCreated {
			assert.Equal(t, events.SeverityInfo, entry.Severity)
			assert.Equal(t, events.CategorySecurity, entry.Category)
			assert.Equal(t, map[string]string{"secret_id": "s1", "secret_name": "db-password", "username": "alice"}, entry.Details)
		}
		if entry.Type.Name() == events.TypeNameNodeLabelsChangeRequested {
			assert.Equal(t, events.SeverityInfo, entry.Severity)
			assert.Equal(t, events.CategorySecurity, entry.Category)
			nodeLabelDetails = append(nodeLabelDetails, entry.Details)
		}
	}
	assert.ElementsMatch(t, []events.TypeName{
		events.TypeNameNodeJoined, events.TypeNameNodeDisconnected, events.TypeNameServicePruned, events.TypeNameSecretCreated,
		events.TypeNameNodeLabelsChangeRequested, events.TypeNameNodeLabelsChangeRequested,
	}, historyTypes)
	assert.ElementsMatch(t, []map[string]string{
		{"node_id": "n1", "action": "set", "key": "region", "value": "", "username": "alice"},
		{"node_id": "n1", "action": "remove", "key": "region"},
	}, nodeLabelDetails)
	families, err := registry.Gather()
	require.NoError(t, err)
	counts := make(map[string]float64)
	for _, family := range families {
		if family.GetName() == "test_events_total" {
			for _, metric := range family.Metric {
				counts[metric.Label[0].GetValue()] = metric.Counter.GetValue()
			}
		}
	}
	assert.Equal(t, map[string]float64{
		"SecretCreated": 1, "NodeJoined": 1, "NodeDisconnected": 1, "ServicePruned": 1, "NodeLabelsChangeRequested": 2,
	}, counts)
}

func TestMessengerHealthAndLegacyNotificationFailureAreNotProjected(t *testing.T) {
	for _, eventType := range []events.TypeName{
		events.TypeNameMessengerUnavailable,
		events.TypeNameMessengerAvailable,
		events.TypeNameMessengerMisconfigured,
		events.TypeNameMessengerDeliverySucceeded,
		events.TypeNameSendNotificationFailed,
	} {
		assert.NotContains(t, projectionEventTypes(), eventType)
		assert.False(t, eventType.Valid())
	}
}

func TestSyncPauseAuthorSurvivesDelivery(t *testing.T) {
	ctx := security.ContextWithUser(t.Context(), security.User{Name: "operator"})
	stack := events.SyncPauseEvent{Scope: "stack", StackName: "app"}
	service := events.SyncPauseEvent{Scope: "service", StackName: "app", ServiceName: "api"}
	for _, tc := range []struct {
		event events.Event
		want  map[string]string
	}{
		{&events.SyncPaused{SyncPauseEvent: service}, map[string]string{
			"scope": "service", "stack_name": "app", "service_name": "api", "username": "operator",
		}},
		{&events.SyncResumed{SyncPauseEvent: stack}, map[string]string{
			"scope": "stack", "stack_name": "app", "username": "operator",
		}},
		{&events.SyncPauseExpired{SyncPauseEvent: stack}, map[string]string{
			"scope": "stack", "stack_name": "app",
		}},
	} {
		t.Run(tc.event.Type().String(), func(t *testing.T) {
			payload, err := codec.Encode(security.EnrichEvent()(ctx, tc.event))
			require.NoError(t, err)
			delivered, err := codec.Decode(tc.event.Type().Name(), codec.Version, payload)
			require.NoError(t, err)
			assert.Equal(t, tc.want, delivered.Details())
		})
	}
}
