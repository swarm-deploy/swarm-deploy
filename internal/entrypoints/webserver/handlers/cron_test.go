package handlers

import (
	"net/http"
	"net/http/httptest"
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

func cronAPI(t *testing.T, h *handler) http.Handler {
	t.Helper()
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)
	return server
}

const cronStartPath = "/api/v1/swarm/services/svc/cron/runs"

func cronRequest(method, route, key string) *http.Request {
	r := httptest.NewRequest(method, route, nil)
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	return r
}

func TestCronRoutesWhenDisabled(t *testing.T) {
	api := cronAPI(t, &handler{})
	for _, tt := range []struct{ method, route string }{
		{http.MethodGet, "/api/v1/cron/runs?service_name=prod_backup"},
		{http.MethodGet, "/api/v1/cron/runs/run-1/artifacts"},
		{http.MethodPost, cronStartPath},
	} {
		t.Run(tt.method+" "+tt.route, func(t *testing.T) {
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, cronRequest(tt.method, tt.route, "key"))
			assert.Equal(t, http.StatusNotFound, rec.Code)
			assert.JSONEq(t, `{"error_code":"cron_disabled","error_message":"Cron Controller integration is disabled"}`, rec.Body.String())
		})
	}
}

func TestUnusedCronRoutesRemoved(t *testing.T) {
	client := cronmock.NewMockClient(gomock.NewController(t))
	api := cronAPI(t, &handler{cron: client, cronEnabled: true})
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
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, cronRequest(tt.method, "/api/v1/cron"+tt.route, "key"))
			assert.Equal(t, http.StatusNotFound, rec.Code)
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
			api := cronAPI(t, &handler{cron: client, cronEnabled: true})
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, cronRequest(http.MethodPost, cronStartPath, "key"))
			assert.Equal(t, tt.want, rec.Code)
			assert.Contains(t, rec.Body.String(), `"error_code":"`+tt.code+`"`)
			assert.NotContains(t, rec.Body.String(), "private diagnostic")
			assert.Contains(t, rec.Body.String(), `"reason":"REASON"`)
			assert.Contains(t, rec.Body.String(), `"blocking_run_id":"run-2"`)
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
	api := cronAPI(t, &handler{cron: client})
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, cronRequest(http.MethodGet,
		"/api/v1/cron/runs?stack_name=prod&service_name=prod_backup&cursor=opaque%3D1%2B2", ""))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{
		"runs":[{"run_id":"previous","trigger_source":"scheduler","actor":"","status":"succeeded","reason":"",
			"scheduled_at":"2026-12-12T00:59:00Z","created_at":"2026-12-12T01:00:00Z",
			"artifacts":[{"artifact_id":"a1","fields":{"result":"ok"}}],
			"artifacts_next_cursor":"more-artifacts"}],
		"next_cursor":"next","schedule_gaps":[{"reason":"schedule_removed"}]
	}`, rec.Body.String())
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
	api := cronAPI(t, &handler{cron: client})
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, cronRequest(http.MethodGet, "/api/v1/cron/runs/run-1/artifacts?cursor=page%2B2", ""))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"artifacts":[{"artifact_id":"a1","fields":{"result":"false","note":""}}],
		"output_fields":["result","note"],"next_cursor":"next"}`, rec.Body.String())
}

func TestCronHistoryRequiresServiceName(t *testing.T) {
	client := cronmock.NewMockClient(gomock.NewController(t))
	api := cronAPI(t, &handler{cron: client})
	for _, route := range []string{"/runs", "/runs?service_name=", "/runs?service_name=+"} {
		t.Run(route, func(t *testing.T) {
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, cronRequest(http.MethodGet, "/api/v1/cron"+route, ""))
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		})
	}
}

func TestCronLaunchRequiresIdempotencyKey(t *testing.T) {
	client := cronmock.NewMockClient(gomock.NewController(t))
	api := cronAPI(t, &handler{cron: client})
	for _, key := range []string{"", " "} {
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, cronRequest(http.MethodPost, cronStartPath, key))
		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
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
			api := cronAPI(t, &handler{cron: mock})
			req := cronRequest(http.MethodPost, cronStartPath, "key")
			req.Header.Set("Actor", "untrusted-header")
			if tt.operator != "" {
				req = req.WithContext(security.ContextWithUser(req.Context(), security.User{Name: tt.operator}))
			}
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
			assert.JSONEq(t, `{"run_id":"run"}`, rec.Body.String())
		})
	}
}
