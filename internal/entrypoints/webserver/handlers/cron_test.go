package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain/cronmock"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
	"go.uber.org/mock/gomock"
)

func cronAPI(t *testing.T, h *handler) http.Handler {
	t.Helper()
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(h.HandleHTTPError))
	require.NoError(t, err)
	return server
}

func cronRequest(method, route, body, key string) *http.Request {
	r := httptest.NewRequest(method, "/api/v1/cron"+route, strings.NewReader(body))
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Swarm-Deploy-Action", "cron")
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
	}
	return r
}

func TestCronRoutesWhenDisabled(t *testing.T) {
	api := cronAPI(t, &handler{})
	for _, tt := range []struct{ method, route, body string }{
		{"GET", "/jobs", ""},
		{"GET", "/runs", ""},
		{"GET", "/runs?page_size=500", ""},
		{"GET", "/runs/run-1", ""},
		{"GET", "/runs/run-1/artifacts", ""},
		{"GET", "/runs/run-1/tasks/task-1/logs", ""},
		{"GET", "/jobs/job-1/preview", ""},
		{"POST", "/jobs/job-1/runs", `{"service_id":"svc","service_version":1}`},
		{"POST", "/runs/run-1/rerun", `{"service_id":"svc","service_version":1}`},
		{"POST", "/runs/run-1/resolve", `{"service_id":"svc","service_removed":true,"reason":"checked"}`},
	} {
		t.Run(tt.method+" "+tt.route, func(t *testing.T) {
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, cronRequest(tt.method, tt.route, tt.body, "key"))
			assert.Equal(t, http.StatusNotFound, rec.Code)
			assert.JSONEq(t, `{"error_code":"cron_disabled","error_message":"Cron Controller integration is disabled"}`, rec.Body.String())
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
			client.EXPECT().GetLaunchPreview(gomock.Any(), "job-1", "run-1").Return(domain.LaunchPreview{},
				&domain.OperationError{Kind: tt.kind, Message: "reason message", Reason: "REASON", BlockingRunID: "run-2"})
			api := cronAPI(t, &handler{cron: client, cronEnabled: true})
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, cronRequest(http.MethodGet, "/jobs/job-1/preview?rerun_of=run-1", "", ""))
			assert.Equal(t, tt.want, rec.Code)
			assert.Contains(t, rec.Body.String(), `"error_code":"`+tt.code+`"`)
			assert.Contains(t, rec.Body.String(), `"reason":"REASON"`)
			assert.Contains(t, rec.Body.String(), `"blocking_run_id":"run-2"`)
			configResponse, err := (&handler{cronEnabled: true}).GetConfig(t.Context())
			require.NoError(t, err)
			assert.True(t, configResponse.Web.UI.CronEnabled)
		})
	}
}

func TestCronRunQueryAndCoverage(t *testing.T) {
	client := cronmock.NewMockClient(gomock.NewController(t))
	empty, field := "", "note"
	from := time.Date(2026, 12, 12, 1, 0, 0, 0, time.UTC)
	client.EXPECT().ListRuns(gomock.Any(), domain.ListRunsQuery{
		JobID: "job", StackName: "prod", ServiceName: "prod_backup",
		Statuses: []string{"succeeded", "missed"}, TriggerSources: []string{"scheduler"},
		From: &from, ArtifactsQuery: domain.ArtifactsQuery{FieldName: &field, FieldValue: &empty, PageSize: 1, Cursor: "cursor"},
	}).Return(domain.ListRunsResult{
		ScheduleGaps: []domain.ScheduleGap{{JobID: "job", Reason: "schedule_removed"}},
		Coverage:     &domain.Coverage{IncompleteObservations: 2},
	}, nil)
	api := cronAPI(t, &handler{cron: client})
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, cronRequest(http.MethodGet,
		"/runs?job_id=job&stack_name=prod&service_name=prod_backup&status=succeeded&status=missed&source=scheduler"+
			"&from=2026-12-12T01:00:00Z&field_name=note&field_value=&page_size=1&cursor=cursor", "", ""))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"runs":[]`)
	assert.Contains(t, rec.Body.String(), `"incomplete_observations":2`)
	assert.Contains(t, rec.Body.String(), `"reason":"schedule_removed"`)
}

func TestCronValidationRejectsBeforeCallingController(t *testing.T) {
	client := cronmock.NewMockClient(gomock.NewController(t))
	api := cronAPI(t, &handler{cron: client, authStrategy: config.AuthenticationStrategyNone})
	for _, tt := range []struct {
		method, route, body, key string
	}{
		{"GET", "/runs?field_name=note", "", ""},
		{"GET", "/runs?field_type=number", "", ""},
		{"GET", "/runs?field_name=note&field_value=bad&field_type=boolean", "", ""},
		{"GET", "/runs?field_name=note&field_value=2&field_type=invalid", "", ""},
		{"GET", "/runs?from=2026-12-12T01:00:00Z&to=2026-12-12T00:00:00Z", "", ""},
		{"GET", "/runs/run-1/artifacts?field_value=note", "", ""},
		{"GET", "/runs/run-1/artifacts?page_size=101", "", ""},
		{"GET", "/runs/run-1/tasks/task-1/logs?tail=201", "", ""},
		{"POST", "/jobs/job/runs", `{"service_id":"svc","service_version":1}`, ""},
		{"POST", "/runs/run-1/rerun", `{"service_id":"svc","service_version":1}`, " "},
		{"POST", "/runs/run-1/resolve", `{"service_id":"svc","service_removed":false,"reason":"checked"}`, "key"},
		{"POST", "/runs/run-1/resolve", `{"service_id":"svc","service_removed":true,"reason":" "}`, "key"},
	} {
		t.Run(tt.method+" "+tt.route, func(t *testing.T) {
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, cronRequest(tt.method, tt.route, tt.body, tt.key))
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), `"error_code":"invalid_argument"`)
			assert.Contains(t, rec.Body.String(), `"error_message":"`)
		})
	}
}

func TestCronLaunchRequiresServiceVersion(t *testing.T) {
	for _, route := range []string{"/jobs/job/runs", "/runs/run-1/rerun"} {
		t.Run(route, func(t *testing.T) {
			client := cronmock.NewMockClient(gomock.NewController(t))
			api := cronAPI(t, &handler{cron: client, authStrategy: config.AuthenticationStrategyNone})
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, cronRequest(http.MethodPost, route, `{"service_id":"svc"}`, "key"))
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), `"error_code":"invalid_argument"`)
		})
	}
}

func TestCronMutationIdentity(t *testing.T) {
	for _, tt := range []struct {
		auth, operator, actor string
		want                  int
	}{
		{config.AuthenticationStrategyBasic, "", "", http.StatusForbidden},
		{config.AuthenticationStrategyAuthProxy, " ", "", http.StatusForbidden},
		{config.AuthenticationStrategyBasic, "basic-operator", "basic-operator", http.StatusAccepted},
		{config.AuthenticationStrategyAuthProxy, "proxy-operator", "proxy-operator", http.StatusAccepted},
		{config.AuthenticationStrategyNone, "ignored", "", http.StatusAccepted},
	} {
		t.Run(tt.auth+"/"+tt.operator, func(t *testing.T) {
			mock := cronmock.NewMockClient(gomock.NewController(t))
			version := uint64(0)
			if tt.want == http.StatusAccepted {
				mock.EXPECT().StartRun(gomock.Any(), domain.StartRunRequest{
					JobID: "job", ServiceID: "svc", ServiceVersion: &version,
					Actor: tt.actor, Source: "web", IdempotencyKey: "key",
				}).Return(domain.Run{RunID: "run"}, nil)
			}
			api := cronAPI(t, &handler{cron: mock, authStrategy: tt.auth})
			req := cronRequest("POST", "/jobs/job/runs",
				`{"service_id":"svc","service_version":0,"actor":"impostor","source":"scheduler"}`, "key")
			req.Header.Set("Actor", "untrusted-header")
			if tt.operator != "" {
				req = req.WithContext(security.ContextWithUser(req.Context(), security.User{Name: tt.operator}))
			}
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, req)
			assert.Equal(t, tt.want, rec.Code, rec.Body.String())
			if tt.want == http.StatusForbidden {
				assert.Contains(t, rec.Body.String(), `"error_code":"forbidden"`)
			} else {
				assert.Contains(t, rec.Body.String(), `"run_id":"run"`)
			}
		})
	}
}

func TestCronRerunAndResolve(t *testing.T) {
	mock := cronmock.NewMockClient(gomock.NewController(t))
	version := uint64(10)
	gomock.InOrder(
		mock.EXPECT().GetRun(gomock.Any(), "original").
			Return(domain.RunDetails{Run: &domain.Run{RunID: "original", JobID: "job"}}, nil),
		mock.EXPECT().StartRun(gomock.Any(), domain.StartRunRequest{
			JobID: "job", RerunOf: "original", ServiceID: "svc", ServiceVersion: &version,
			Actor: "operator", Source: "web", IdempotencyKey: "rerun-key",
		}).Return(domain.Run{RunID: "rerun"}, nil),
		mock.EXPECT().ResolveRun(gomock.Any(), domain.ResolveRunRequest{
			RunID: "rerun", ServiceID: "svc", ServiceRemoved: true, Actor: "operator",
			Reason: "checked", IdempotencyKey: "resolve-key",
		}).Return(domain.Run{RunID: "rerun"}, nil),
	)
	api := cronAPI(t, &handler{cron: mock, authStrategy: config.AuthenticationStrategyBasic})
	for _, tt := range []struct {
		route, body, key string
		want             int
	}{
		{"/runs/original/rerun", `{"service_id":"svc","service_version":10}`, "rerun-key", http.StatusAccepted},
		{"/runs/rerun/resolve", `{"service_id":"svc","service_removed":true,"reason":"checked"}`, "resolve-key", http.StatusOK},
	} {
		req := cronRequest("POST", tt.route, tt.body, tt.key)
		req = req.WithContext(security.ContextWithUser(req.Context(), security.User{Name: "operator"}))
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		assert.Equal(t, tt.want, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), `"run_id":"rerun"`)
	}
}
