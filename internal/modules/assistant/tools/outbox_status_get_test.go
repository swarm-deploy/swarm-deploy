package tools

import (
	jsonv1 "encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestOutboxStatusGetReturnsSafeFailureDiagnostics(t *testing.T) {
	db := testutil.OpenSQLite(t)
	repository := outbox.New(db)
	now := time.Date(2026, time.December, 1, 19, 30, 0, 0, time.UTC)
	const sensitiveSubscription = "alert:telegram:bot-identity:private-chat:42"
	require.NoError(t, repository.Publish(t.Context(), &events.NodeJoined{
		NodeID: "node", NodeName: "node", Role: "worker",
	}, []string{sensitiveSubscription}, now.Add(-10*time.Minute)))
	_, err := db.Exec(t.Context(), `UPDATE outbox_deliveries
		SET status='failed', attempts=12, last_error='handler_failed', updated_at=?`, now.Add(-time.Minute))
	require.NoError(t, err)

	tool := NewOutboxStatusGet(repository)
	tool.now = func() time.Time { return now }
	result, err := tool.Execute(t.Context(), routing.Request{})
	require.NoError(t, err)
	response, ok := result.Payload.(outboxStatusResponse)
	require.True(t, ok)
	assert.Equal(t, outboxStatusFailing, response.Status)
	assert.Equal(t, 1, response.Queue.Failed)
	require.Len(t, response.Findings, 1)
	assert.Equal(t, "terminal_delivery_failed", response.Findings[0].Code)
	require.Len(t, response.ProblemGroups, 1)
	assert.Equal(t, "alert_notification", response.ProblemGroups[0].Destination)
	require.Len(t, response.Samples, 1)
	assert.Equal(t, "alert_notification", response.Samples[0].Destination)

	encoded, err := jsonv1.Marshal(response)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), sensitiveSubscription)
	assert.NotContains(t, string(encoded), "private-chat")
}

func TestOutboxStatusGetDefinition(t *testing.T) {
	definition := NewOutboxStatusGet(outbox.New(testutil.OpenSQLite(t))).Definition()
	assert.Equal(t, config.AssistantToolNameOutboxStatusGet, definition.Name)
	assert.False(t, definition.Writable)
	assert.False(t, definition.Terminal)
	assert.Equal(t, "object", definition.ParametersJSONSchema["type"])
}

func TestMapOutboxStatusHealth(t *testing.T) {
	now := time.Date(2026, time.December, 1, 19, 30, 0, 0, time.UTC)
	testCases := []struct {
		name     string
		counts   outbox.StatusDeliveryCounts
		want     string
		findings []string
	}{
		{name: "healthy", want: outboxStatusHealthy, findings: []string{}},
		{name: "expired lease", counts: outbox.StatusDeliveryCounts{ExpiredLeases: 1},
			want: outboxStatusDegraded, findings: []string{"delivery_lease_expired"}},
		{name: "stalled", counts: outbox.StatusDeliveryCounts{StaleDue: 2},
			want: outboxStatusDegraded, findings: []string{"delivery_backlog_stalled"}},
		{name: "terminal failure", counts: outbox.StatusDeliveryCounts{Failed: 1, StaleDue: 2},
			want:     outboxStatusFailing,
			findings: []string{"terminal_delivery_failed", "delivery_backlog_stalled"}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			response := mapOutboxStatus(outbox.StatusSnapshot{ObservedAt: now, Deliveries: testCase.counts})
			assert.Equal(t, testCase.want, response.Status)
			codes := make([]string, 0, len(response.Findings))
			for _, finding := range response.Findings {
				codes = append(codes, finding.Code)
			}
			assert.Equal(t, testCase.findings, codes)
		})
	}
}
