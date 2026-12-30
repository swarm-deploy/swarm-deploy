package handlers

import (
	"encoding/json/v2"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain/cronmock"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
	"go.uber.org/mock/gomock"
)

func TestCronRoutesWhenDisabled(t *testing.T) {
	h := &handler{}
	_, runs := h.ListCronRuns(t.Context(), generated.ListCronRunsParams{ServiceName: "prod_backup"})
	_, artifacts := h.ListCronRunArtifacts(t.Context(), generated.ListCronRunArtifactsParams{RunID: "run-1"})
	_, start := h.StartCronRun(t.Context(), generated.StartCronRunParams{ServiceID: "svc", IdempotencyKey: "key"})
	for _, err := range []error{runs, artifacts, start} {
		var failure *generated.APIErrorStatusCode
		require.ErrorAs(t, err, &failure)
		assert.Equal(t, http.StatusNotFound, failure.StatusCode)
		assert.Equal(t, "cron_disabled", failure.Response.ErrorCode)
		assert.Equal(t, "Cron Controller integration is disabled", failure.Response.ErrorMessage)
	}
}

func TestUnusedCronRoutesRemoved(t *testing.T) {
	client := cronmock.NewMockClient(gomock.NewController(t))
	h := &handler{cron: client, cronEnabled: true}
	api, err := generated.NewServer(h, h)
	require.NoError(t, err)
	for _, tt := range []struct{ method, route string }{
		{http.MethodGet, "/jobs"},
		{http.MethodGet, "/jobs/job-1/preview"},
		{http.MethodPost, "/jobs/job-1/runs"},
		{http.MethodGet, "/runs/run-1"},
		{http.MethodGet, "/runs/run-1/tasks/task-1/logs"},
		{http.MethodPost, "/runs/run-1/rerun"},
		{http.MethodPost, "/runs/run-1/resolve"},
	} {
		t.Run(tt.method+" "+tt.route, func(t *testing.T) {
			_, found := api.FindRoute(tt.method, "/api/v1/cron"+tt.route)
			assert.False(t, found)
		})
	}
}

func TestCronUnavailableAndBusinessErrors(t *testing.T) {
	for _, tt := range []struct {
		kind error
		code string
		want int
	}{
		{domain.ErrUnavailable, "cron_unavailable", http.StatusServiceUnavailable},
		{domain.ErrInvalidArgument, "invalid_argument", http.StatusBadRequest},
		{domain.ErrNotFound, "not_found", http.StatusNotFound},
		{domain.ErrConflict, "conflict", http.StatusConflict},
		{domain.ErrUnprocessable, "unprocessable_entity", http.StatusUnprocessableEntity},
	} {
		t.Run(tt.code, func(t *testing.T) {
			client := cronmock.NewMockClient(gomock.NewController(t))
			client.EXPECT().StartServiceRun(gomock.Any(), "svc", "", "key").Return("",
				&domain.OperationError{Kind: tt.kind, Message: "private diagnostic", Reason: "REASON", BlockingRunID: "run-2"})
			h := &handler{cron: client, cronEnabled: true}
			_, err := h.StartCronRun(t.Context(), generated.StartCronRunParams{ServiceID: "svc", IdempotencyKey: "key"})
			var failure *generated.APIErrorStatusCode
			require.ErrorAs(t, err, &failure)
			assert.Equal(t, tt.want, failure.StatusCode)
			assert.Equal(t, tt.code, failure.Response.ErrorCode)
			encoded, err := json.Marshal(&failure.Response)
			require.NoError(t, err)
			assert.NotContains(t, string(encoded), "private diagnostic")
			assert.Contains(t, string(encoded), `"reason":"REASON"`)
			assert.Contains(t, string(encoded), `"blocking_run_id":"run-2"`)
			configResponse, err := (&handler{cronEnabled: true}).GetConfig(t.Context())
			require.NoError(t, err)
			assert.True(t, configResponse.Web.UI.CronEnabled)
		})
	}
}

func TestCronRunHistoryIsScopedAndCompact(t *testing.T) {
	client := cronmock.NewMockClient(gomock.NewController(t))
	created := time.Date(2026, 12, 12, 1, 0, 0, 0, time.UTC)
	scheduled := created.Add(-time.Minute)
	client.EXPECT().ListServiceRuns(gomock.Any(), "prod_backup", "prod", "opaque=1+2").
		Return(domain.ServiceRunsResult{
			Runs: []domain.ServiceRun{{
				Run: domain.Run{
					RunID: "previous", JobID: "job", ServiceID: "old-service", Status: "succeeded", TriggerSource: "scheduler",
					ScheduledAt: &scheduled, CreatedAt: &created, SpecSummary: &domain.SpecSummary{Image: "image"},
				},
				Artifacts:           []domain.Artifact{{ArtifactID: "a1", Fields: map[string]domain.ArtifactValue{"result": {Value: "ok"}}}},
				ArtifactsNextCursor: "more-artifacts",
			}},
			NextCursor: "next", ScheduleGaps: []domain.ScheduleGap{{JobID: "job", Reason: "schedule_removed"}},
		}, nil)
	h := &handler{cron: client}
	result, err := h.ListCronRuns(t.Context(), generated.ListCronRunsParams{ServiceName: "prod_backup", StackName: generated.NewOptString("prod"), Cursor: generated.NewOptString("opaque=1+2")})
	require.NoError(t, err)
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"runs":[{"run_id":"previous","trigger_source":"scheduler","actor":"","status":"succeeded","reason":"",
			"scheduled_at":"2026-12-12T00:59:00Z","created_at":"2026-12-12T01:00:00Z",
			"artifacts":[{"artifact_id":"a1","fields":{"result":"ok"}}],
			"artifacts_next_cursor":"more-artifacts"}],
		"next_cursor":"next","schedule_gaps":[{"reason":"schedule_removed"}]
	}`, string(encoded))
}

func TestCronRunArtifactsAreCompactAndPaginated(t *testing.T) {
	client := cronmock.NewMockClient(gomock.NewController(t))
	client.EXPECT().ListRunArtifacts(gomock.Any(), "run-1", domain.ArtifactsQuery{Cursor: "page+2"}).
		Return(domain.ListArtifactsResult{
			Artifacts: []domain.Artifact{{
				ArtifactID: "a1", RunID: "run-1", TaskID: "task-1", Stream: "stdout",
				Fields:          map[string]domain.ArtifactValue{"result": {Type: "boolean", Value: "false"}, "note": {Type: "string", Value: ""}},
				SanitizedSource: `{"result":false,"note":""}`,
			}},
			OutputFields: []string{"result", "note"}, NextCursor: "next",
		}, nil)
	h := &handler{cron: client}
	result, err := h.ListCronRunArtifacts(t.Context(), generated.ListCronRunArtifactsParams{RunID: "run-1", Cursor: generated.NewOptString("page+2")})
	require.NoError(t, err)
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	assert.JSONEq(t, `{"artifacts":[{"artifact_id":"a1","fields":{"result":"false","note":""}}],
		"output_fields":["result","note"],"next_cursor":"next"}`, string(encoded))
}

func TestCronRequiredInputs(t *testing.T) {
	h := &handler{cron: cronmock.NewMockClient(gomock.NewController(t))}
	for _, value := range []string{"", " "} {
		_, listErr := h.ListCronRuns(t.Context(), generated.ListCronRunsParams{ServiceName: value})
		_, startErr := h.StartCronRun(t.Context(), generated.StartCronRunParams{ServiceID: "svc", IdempotencyKey: value})
		for _, err := range []error{listErr, startErr} {
			var failure *generated.APIErrorStatusCode
			require.ErrorAs(t, err, &failure)
			assert.Equal(t, http.StatusBadRequest, failure.StatusCode)
		}
	}
}

func TestCronMutationIdentity(t *testing.T) {
	for _, tt := range []struct {
		name, operator, actor string
	}{
		{"anonymous", "", ""},
		{"whitespace operator", " ", ""},
		{"authenticated operator", "basic-operator", "basic-operator"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mock := cronmock.NewMockClient(gomock.NewController(t))
			mock.EXPECT().StartServiceRun(gomock.Any(), "svc", tt.actor, "key").Return("run", nil)
			ctx := t.Context()
			if tt.operator != "" {
				ctx = security.ContextWithUser(ctx, security.User{Name: tt.operator})
			}
			response, err := (&handler{cron: mock}).StartCronRun(ctx, generated.StartCronRunParams{ServiceID: "svc", IdempotencyKey: "key"})
			require.NoError(t, err)
			encoded, err := json.Marshal(response)
			require.NoError(t, err)
			assert.JSONEq(t, `{"run_id":"run"}`, string(encoded))
		})
	}
}
