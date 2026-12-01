package outbox

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.opentelemetry.io/otel/trace"
)

func TestListPublications(t *testing.T) {
	db := testutil.OpenSQLite(t)
	repository := New(db)
	firstAt := time.Date(2026, time.October, 27, 10, 0, 0, 0, time.UTC)
	spanContext := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: trace.FlagsSampled,
	})
	ctx := trace.ContextWithSpanContext(t.Context(), spanContext)
	require.NoError(t, repository.Publish(ctx, &events.NodeJoined{
		NodeID: "node-1", NodeName: "first", Role: "worker",
	}, []string{"subscriber"}, firstAt))
	require.NoError(t, repository.Publish(t.Context(), &events.NodeDisconnected{
		NodeID: "node-2", NodeName: "second", Status: "down",
	}, []string{"subscriber"}, firstAt.Add(time.Second)))

	testCases := []struct {
		name   string
		filter ListFilter
		want   []events.TypeName
	}{
		{name: "all", want: []events.TypeName{events.TypeNameNodeJoined, events.TypeNameNodeDisconnected}},
		{name: "event type", filter: ListFilter{EventType: events.TypeNameNodeDisconnected},
			want: []events.TypeName{events.TypeNameNodeDisconnected}},
		{name: "empty", filter: ListFilter{EventType: events.TypeNameDeployFailed}, want: []events.TypeName{}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			publications, err := repository.ListPublications(t.Context(), testCase.filter)
			require.NoError(t, err)
			types := make([]events.TypeName, 0, len(publications))
			for _, publication := range publications {
				types = append(types, publication.Type)
				assert.NotEmpty(t, publication.Envelope.ID)
				assert.NotNil(t, publication.Envelope.Event)
			}
			assert.Equal(t, testCase.want, types)
		})
	}

	publications, err := repository.ListPublications(t.Context(), ListFilter{})
	require.NoError(t, err)
	assert.Equal(t, firstAt, publications[0].Envelope.OccurredAt)
	assert.NotEmpty(t, publications[0].Traceparent)
	assert.Less(t, publications[0].Envelope.PublicationSequence, publications[1].Envelope.PublicationSequence)
	joined, ok := publications[0].Envelope.Event.(*events.NodeJoined)
	require.True(t, ok)
	assert.Equal(t, "first", joined.NodeName)
}

func TestListRejectsInvalidPayload(t *testing.T) {
	db := testutil.OpenSQLite(t)
	repository := New(db)
	require.NoError(t, repository.Publish(t.Context(), &events.NodeJoined{
		NodeID: "node-1", NodeName: "first", Role: "worker",
	}, []string{"subscriber"}, time.Now().UTC()))
	_, err := db.Exec(t.Context(), "UPDATE outbox_events SET payload='[]'")
	require.NoError(t, err)

	_, err = repository.ListPublications(t.Context(), ListFilter{})
	require.ErrorIs(t, err, ErrInvalidPayload)
}

func TestListDeliveries(t *testing.T) {
	db := testutil.OpenSQLite(t)
	repository := New(db)
	now := time.Date(2026, time.October, 27, 10, 0, 0, 0, time.UTC)
	require.NoError(t, repository.Publish(t.Context(), &events.NodeJoined{
		NodeID: "node-1", NodeName: "first", Role: "worker",
	}, []string{"alert:telegram:first", "alert:telegram:second", "other"}, now))
	_, err := db.Exec(t.Context(), `UPDATE outbox_deliveries SET status='failed'
		WHERE subscription_id='alert:telegram:second'`)
	require.NoError(t, err)

	testCases := []struct {
		name   string
		filter ListDeliveriesFilter
		want   []string
	}{
		{name: "all", want: []string{"alert:telegram:first", "alert:telegram:second", "other"}},
		{
			name:   "subscription prefix",
			filter: ListDeliveriesFilter{SubscriptionIDPrefix: "alert:telegram:"},
			want:   []string{"alert:telegram:first", "alert:telegram:second"},
		},
		{
			name: "status",
			filter: ListDeliveriesFilter{
				Statuses: []DeliveryStatus{DeliveryStatusFailed},
			},
			want: []string{"alert:telegram:second"},
		},
		{
			name: "combined",
			filter: ListDeliveriesFilter{
				SubscriptionIDPrefix: "alert:telegram:",
				Statuses:             []DeliveryStatus{DeliveryStatusPending},
			},
			want: []string{"alert:telegram:first"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			deliveries, listErr := repository.ListDeliveries(t.Context(), testCase.filter)
			require.NoError(t, listErr)
			subscriptions := make([]string, 0, len(deliveries))
			for _, delivery := range deliveries {
				subscriptions = append(subscriptions, delivery.SubscriptionID)
				assert.NotEmpty(t, delivery.EventID)
				assert.NotEmpty(t, delivery.Status)
			}
			assert.ElementsMatch(t, testCase.want, subscriptions)
		})
	}
}

func TestInspectStatus(t *testing.T) {
	now := time.Date(2026, time.December, 1, 19, 30, 0, 0, time.UTC)
	testCases := []struct {
		name  string
		setup func(t *testing.T, repository *Repository)
		check func(t *testing.T, snapshot StatusSnapshot)
	}{
		{
			name: "empty",
			check: func(t *testing.T, snapshot StatusSnapshot) {
				assert.Equal(t, now, snapshot.ObservedAt)
				assert.Zero(t, snapshot.Publications)
				assert.Equal(t, StatusDeliveryCounts{}, snapshot.Deliveries)
				assert.Nil(t, snapshot.OldestRetainedAt)
				assert.Nil(t, snapshot.OldestDueAt)
				assert.Nil(t, snapshot.OldestFailedAt)
				assert.Empty(t, snapshot.ProblemGroups)
				assert.Empty(t, snapshot.Samples)
			},
		},
		{
			name: "mixed delivery states",
			setup: func(t *testing.T, repository *Repository) {
				db := repository.db
				require.NoError(t, repository.Publish(t.Context(), &events.NodeJoined{
					NodeID: "stale", NodeName: "stale", Role: "worker",
				}, []string{"event-history"}, now.Add(-10*time.Minute)))
				require.NoError(t, repository.Publish(t.Context(), &events.NodeJoined{
					NodeID: "retry", NodeName: "retry", Role: "worker",
				}, []string{"notification:telegram:private"}, now.Add(-4*time.Minute)))
				_, err := db.Exec(t.Context(), `UPDATE outbox_deliveries
					SET attempts=2, available_at=?, updated_at=? WHERE subscription_id=?`,
					now.Add(time.Minute), now.Add(-time.Minute), "notification:telegram:private")
				require.NoError(t, err)

				require.NoError(t, repository.Publish(t.Context(), &events.NodeJoined{
					NodeID: "processing", NodeName: "processing", Role: "worker",
				}, []string{"service-metadata"}, now.Add(-6*time.Minute)))
				_, err = db.Exec(t.Context(), `UPDATE outbox_deliveries
					SET status='processing', attempts=1, lease_token='token', lease_until=?, updated_at=?
					WHERE subscription_id='service-metadata'`, now.Add(-time.Minute), now.Add(-2*time.Minute))
				require.NoError(t, err)

				require.NoError(t, repository.Publish(t.Context(), &events.NodeJoined{
					NodeID: "failed", NodeName: "failed", Role: "worker",
				}, []string{"alert:telegram:bot:private-chat:42", "event-metrics"}, now.Add(-7*time.Minute)))
				_, err = db.Exec(t.Context(), `UPDATE outbox_deliveries
					SET status='failed', attempts=12, last_error='handler_failed', updated_at=?
					WHERE subscription_id='alert:telegram:bot:private-chat:42'`, now.Add(-2*time.Minute))
				require.NoError(t, err)
				_, err = db.Exec(t.Context(), `UPDATE outbox_deliveries SET status='delivered'
					WHERE subscription_id='event-metrics'`)
				require.NoError(t, err)

				require.NoError(t, repository.Publish(t.Context(), &events.NodeJoined{
					NodeID: "fresh", NodeName: "fresh", Role: "worker",
				}, []string{"alert-management"}, now.Add(-time.Minute)))
			},
			check: func(t *testing.T, snapshot StatusSnapshot) {
				assert.Equal(t, 5, snapshot.Publications)
				assert.Equal(t, StatusDeliveryCounts{
					Total: 6, Pending: 3, Due: 2, StaleDue: 1, ScheduledRetry: 1,
					Processing: 1, ExpiredLeases: 1, Delivered: 1, Failed: 1,
				}, snapshot.Deliveries)
				require.NotNil(t, snapshot.OldestRetainedAt)
				assert.Equal(t, now.Add(-10*time.Minute), *snapshot.OldestRetainedAt)
				require.NotNil(t, snapshot.OldestDueAt)
				assert.Equal(t, now.Add(-10*time.Minute), *snapshot.OldestDueAt)
				require.NotNil(t, snapshot.OldestFailedAt)
				assert.Equal(t, now.Add(-2*time.Minute), *snapshot.OldestFailedAt)
				assert.Len(t, snapshot.ProblemGroups, 3)
				assert.Len(t, snapshot.Samples, 3)
				assert.False(t, snapshot.ProblemGroupsTruncated)
				assert.False(t, snapshot.SamplesTruncated)
				assert.Equal(t, DeliveryStatusFailed, snapshot.Samples[0].Status)
				assert.Equal(t, "handler_failed", snapshot.Samples[0].LastError)
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			repository := New(testutil.OpenSQLite(t))
			if testCase.setup != nil {
				testCase.setup(t, repository)
			}
			snapshot, err := repository.InspectStatus(t.Context(), now, 10)
			require.NoError(t, err)
			testCase.check(t, snapshot)
		})
	}
}

func TestInspectStatusBoundsProblemsWithoutDecodingPayload(t *testing.T) {
	db := testutil.OpenSQLite(t)
	repository := New(db)
	now := time.Date(2026, time.December, 1, 19, 30, 0, 0, time.UTC)
	for index := range 3 {
		require.NoError(t, repository.Publish(t.Context(), &events.NodeJoined{
			NodeID: "node", NodeName: "node", Role: "worker",
		}, []string{"subscriber-" + string(rune('a'+index))}, now.Add(-10*time.Minute)))
	}
	_, err := db.Exec(t.Context(), "UPDATE outbox_events SET payload='[]'")
	require.NoError(t, err)
	_, err = db.Exec(t.Context(), "UPDATE outbox_deliveries SET status='failed', last_error='handler_failed'")
	require.NoError(t, err)

	snapshot, err := repository.InspectStatus(t.Context(), now, 2)
	require.NoError(t, err)
	assert.Equal(t, 3, snapshot.Deliveries.Failed)
	assert.Len(t, snapshot.ProblemGroups, 2)
	assert.Len(t, snapshot.Samples, 2)
	assert.True(t, snapshot.ProblemGroupsTruncated)
	assert.True(t, snapshot.SamplesTruncated)
}

func TestAlertOpeningRecipients(t *testing.T) {
	recipients := []events.AlertRecipient{{BotIdentity: "bot", ChatID: "chat", ThreadID: 3}}
	testCases := []struct {
		name          string
		lookupAlertID string
		invalidSchema bool
		wantFound     bool
		wantErr       error
	}{
		{name: "retained opening", lookupAlertID: "alert-1", wantFound: true},
		{name: "different lifecycle", lookupAlertID: "alert-2"},
		{name: "invalid retained publication", lookupAlertID: "alert-1", invalidSchema: true, wantErr: ErrInvalidPayload},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			db := testutil.OpenSQLite(t)
			repository := New(db)
			require.NoError(t, repository.Publish(t.Context(), &events.AlertOpened{
				Alert:      events.AlertSnapshot{ID: "alert-1", Kind: "node_disconnected", OpenedAt: time.Now().UTC()},
				Recipients: recipients,
			}, []string{"subscriber"}, time.Now().UTC()))
			if testCase.invalidSchema {
				_, err := db.Exec(t.Context(), "UPDATE outbox_events SET schema_version=999")
				require.NoError(t, err)
			}

			got, found, err := repository.AlertOpeningRecipients(t.Context(), testCase.lookupAlertID)
			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.wantFound, found)
			if testCase.wantFound {
				assert.Equal(t, recipients, got)
			} else {
				assert.Empty(t, got)
			}
		})
	}
}

func TestRetainedAlertLifecycleIDs(t *testing.T) {
	testCases := []struct {
		name      string
		event     events.Event
		lookupIDs []string
		want      map[string]bool
	}{
		{
			name: "opened lifecycle",
			event: &events.AlertOpened{
				Alert: events.AlertSnapshot{ID: "alert-1", Kind: "node_disconnected", OpenedAt: time.Now().UTC()},
			},
			lookupIDs: []string{"alert-1", "alert-2"},
			want:      map[string]bool{"alert-1": true},
		},
		{
			name: "resolved lifecycle",
			event: &events.AlertResolved{
				Alert: events.AlertSnapshot{ID: "alert-2", Kind: "node_disconnected", OpenedAt: time.Now().UTC()},
			},
			lookupIDs: []string{"alert-1", "alert-2"},
			want:      map[string]bool{"alert-2": true},
		},
		{
			name: "known IDs only",
			event: &events.AlertOpened{
				Alert: events.AlertSnapshot{ID: "alert-3", Kind: "node_disconnected", OpenedAt: time.Now().UTC()},
			},
			lookupIDs: []string{"alert-1", "alert-2"},
			want:      map[string]bool{},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			db := testutil.OpenSQLite(t)
			repository := New(db)
			require.NoError(t, repository.Publish(
				t.Context(), testCase.event, []string{"subscriber"}, time.Now().UTC(),
			))

			got, err := repository.RetainedAlertLifecycleIDs(t.Context(), testCase.lookupIDs)
			require.NoError(t, err)
			assert.Equal(t, testCase.want, got)
		})
	}
}

func TestRetainedAlertLifecycleIDsKeepsUnsupportedSchema(t *testing.T) {
	db := testutil.OpenSQLite(t)
	repository := New(db)
	require.NoError(t, repository.Publish(t.Context(), &events.AlertResolved{
		Alert: events.AlertSnapshot{ID: "alert-1", Kind: "node_disconnected", OpenedAt: time.Now().UTC()},
	}, []string{"subscriber"}, time.Now().UTC()))
	_, err := db.Exec(t.Context(), "UPDATE outbox_events SET schema_version=999")
	require.NoError(t, err)

	retained, err := repository.RetainedAlertLifecycleIDs(t.Context(), []string{"alert-1", "alert-2"})
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"alert-1": true}, retained)
}
