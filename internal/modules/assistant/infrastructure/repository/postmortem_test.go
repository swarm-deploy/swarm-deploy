package repository

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestPostmortemRepositoryUpsertGetAndPayloadCompatibility(t *testing.T) {
	db := testutil.OpenSQLite(t)
	createPostmortemChat(t, db, "incident")
	repository := NewPostmortemRepository(db)
	location := time.FixedZone("incident-zone", 3*60*60)
	startedAt := time.Date(2026, 12, 1, 12, 0, 0, 0, location)
	endedAt := startedAt.Add(30 * time.Minute)
	createdAt := startedAt.Add(time.Hour)
	value := model.Postmortem{
		ID: "postmortem-one", SourceChatID: "incident", Title: "API outage", Summary: "Requests failed",
		Resources: []model.Resource{{Stack: " prod ", Service: " api "}},
		Impact:    "HTTP 5xx", RootCause: "Network route", Resolution: "Route restored",
		Markdown: "# API outage", IncidentStartedAt: &startedAt, IncidentEndedAt: &endedAt,
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}

	first := upsertPostmortem(t, db, repository, value)
	assert.Equal(t, "postmortem-one", first.ID)
	assert.Equal(t, []model.TimelineEntry{}, first.Timeline)
	assert.Equal(t, []model.CorrectiveAction{}, first.CorrectiveActions)
	assert.Equal(t, []string{}, first.References.AlertIDs)
	assert.Equal(t, []string{}, first.References.DeploymentIDs)
	assert.Equal(t, []model.Resource{{Stack: "prod", Service: "api"}}, first.Resources)
	require.NotNil(t, first.IncidentStartedAt)
	require.NotNil(t, first.IncidentEndedAt)
	assert.Equal(t, startedAt.UTC(), *first.IncidentStartedAt)
	assert.Equal(t, endedAt.UTC(), *first.IncidentEndedAt)
	assert.Equal(t, createdAt.UTC(), first.CreatedAt)

	loaded, found, err := repository.Get(t.Context(), first.ID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, first, loaded)

	var payload string
	require.NoError(t, db.Get(
		t.Context(), &payload, "SELECT payload FROM assistant_artifacts WHERE id = ?", first.ID,
	))
	assert.JSONEq(t, `{
		"impact":"HTTP 5xx",
		"timeline":[],
		"root_cause":"Network route",
		"resolution":"Route restored",
		"corrective_actions":[],
		"references":{"alert_ids":[],"deployment_ids":[]},
		"markdown":"# API outage",
		"incident_ended_at":"2026-12-01T09:30:00Z"
	}`, payload)

	updatedAt := createdAt.Add(time.Hour)
	value.ID = "ignored-new-id"
	value.Title = "Updated API outage"
	value.Summary = "Recovered"
	value.Resources = []model.Resource{{Stack: "prod", Service: "worker"}}
	value.UpdatedAt = updatedAt
	second := upsertPostmortem(t, db, repository, value)
	assert.Equal(t, first.ID, second.ID, "the source chat keeps one logical postmortem")
	assert.Equal(t, first.CreatedAt, second.CreatedAt)
	assert.Equal(t, updatedAt.UTC(), second.UpdatedAt)
	assert.Equal(t, "Updated API outage", second.Title)
	assert.Equal(t, []model.Resource{{Stack: "prod", Service: "worker"}}, second.Resources)

	var resources []model.Resource
	require.NoError(t, db.Select(
		t.Context(), &resources,
		"SELECT stack, service FROM assistant_artifact_resources WHERE artifact_id = ? ORDER BY stack, service",
		first.ID,
	))
	assert.Equal(t, second.Resources, resources, "upsert must replace the previous resource set")

	missing, found, err := repository.Get(t.Context(), "missing")
	require.NoError(t, err)
	assert.False(t, found)
	assert.Zero(t, missing)
}

func TestPostmortemRepositorySearchFiltersAndOrdersStably(t *testing.T) {
	db := testutil.OpenSQLite(t)
	repository := NewPostmortemRepository(db)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	values := []model.Postmortem{
		postmortemRepositoryFixture("b", "chat-b", "API outage", "network failure", "prod", "api", base.Add(3*time.Hour)),
		postmortemRepositoryFixture("a", "chat-a", "API latency", "queue delay", "prod", "worker", base.Add(3*time.Hour)),
		postmortemRepositoryFixture("c", "chat-c", "Auth failure", "token expired", "stage", "api", base.Add(time.Hour)),
	}
	for _, value := range values {
		createPostmortemChat(t, db, value.SourceChatID)
		upsertPostmortem(t, db, repository, value)
	}

	tests := []struct {
		name     string
		filter   model.SearchFilter
		expected []string
	}{
		{name: "stable newest-first order", filter: model.SearchFilter{Limit: 10}, expected: []string{"a", "b", "c"}},
		{name: "text", filter: model.SearchFilter{Query: "QUEUE DELAY", Limit: 10}, expected: []string{"a"}},
		{name: "resource", filter: model.SearchFilter{Stack: "prod", Service: "api", Limit: 10}, expected: []string{"b"}},
		{name: "time range", filter: model.SearchFilter{From: postmortemTimePointer(base.Add(2 * time.Hour)), To: postmortemTimePointer(base.Add(4 * time.Hour)), Limit: 10}, expected: []string{"a", "b"}},
		{name: "limit", filter: model.SearchFilter{Limit: 1}, expected: []string{"a"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			results, err := repository.Search(t.Context(), test.filter)
			require.NoError(t, err)
			ids := make([]string, 0, len(results))
			for _, result := range results {
				ids = append(ids, result.ID)
			}
			assert.Equal(t, test.expected, ids)
		})
	}
}

func upsertPostmortem(
	t *testing.T, db storage.Database, repository *PostmortemRepository, value model.Postmortem,
) model.Postmortem {
	t.Helper()
	var persisted model.Postmortem
	require.NoError(t, db.WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		persisted, err = repository.Upsert(ctx, value)
		return err
	}))
	return persisted
}

func createPostmortemChat(t *testing.T, db storage.Database, id string) {
	t.Helper()
	_, err := conversation.NewSQLHistoryStorage(db).SaveTurns(
		t.Context(), id, conversation.SaveOptions{}, conversation.TokenUsage{},
		conversation.Turn{Role: "user", Content: "Investigate incident"},
	)
	require.NoError(t, err)
}

func postmortemRepositoryFixture(
	id, chatID, title, summary, stack, service string, occurredAt time.Time,
) model.Postmortem {
	return model.Postmortem{
		ID: id, SourceChatID: chatID, Title: title, Summary: summary,
		Resources: []model.Resource{{Stack: stack, Service: service}},
		Timeline:  []model.TimelineEntry{}, CorrectiveActions: []model.CorrectiveAction{},
		References: model.References{AlertIDs: []string{}, DeploymentIDs: []string{}},
		Markdown:   "# " + title, IncidentStartedAt: &occurredAt,
		CreatedAt: occurredAt, UpdatedAt: occurredAt,
	}
}

func postmortemTimePointer(value time.Time) *time.Time { return &value }
