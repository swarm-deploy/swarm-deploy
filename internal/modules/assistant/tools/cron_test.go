package tools

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain/cronmock"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
	"go.uber.org/mock/gomock"
)

func cronExecutor(spec config.Spec, reader CronReader) *Executor {
	return NewExecutor(Dependencies{
		Metrics: metrics.NopMCP{},
		Spec:    spec,
		Cron:    reader,
	})
}

func TestCronToolsRegistrationAndAllowlist(t *testing.T) {
	reader := cronmock.NewMockReader(gomock.NewController(t))
	for _, tt := range []struct {
		name      string
		reader    CronReader
		allowlist []string
		want      []string
	}{
		{name: "disabled"},
		{name: "enabled", reader: reader, want: []string{"cron_job_list", "cron_run_list", "cron_run_get"}},
		{name: "unrelated allowlist", reader: reader, allowlist: []string{"date"}},
		{name: "partial allowlist", reader: reader, allowlist: []string{"cron_run_get"}, want: []string{"cron_run_get"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spec := config.Spec{Assistant: config.AssistantSpec{Tools: tt.allowlist}}
			executor := cronExecutor(spec, tt.reader)
			var registered []string
			for _, def := range executor.Definitions() {
				if def.Category == "cron" {
					registered = append(registered, string(def.Name))
					assert.Equal(t, routing.ToolTierExtended, def.Tier)
					assert.False(t, def.Writable)
					assert.False(t, toolResultCanBeTraced(string(def.Name)))
				}
			}
			assert.ElementsMatch(t, tt.want, registered)
			if len(tt.want) < 3 {
				_, err := executor.Execute(t.Context(), routing.Request{ToolName: "cron_job_list", Payload: `{}`})
				assert.ErrorContains(t, err, "unknown tool")
			}
		})
	}
}

func TestCronJobListReportsMappingAndFilters(t *testing.T) {
	reader := cronmock.NewMockReader(gomock.NewController(t))
	jobs := []domain.Job{
		{JobID: "one", StackName: "prod", ServiceName: "prod_backup", EffectiveTZ: "UTC", Blocked: true},
		{JobID: "two", StackName: "test", ServiceName: "test_backup", MappingError: "invalid_mapping"},
		{
			JobID: "three", StackName: "infra-postgres-backup",
			ServiceName: "infra-postgres-backup_infra-postgres18-backup", EffectiveTZ: "UTC",
		},
	}
	reader.EXPECT().ListJobs(gomock.Any()).Return(domain.ListJobsResult{Jobs: jobs}, nil).Times(2)
	executor := cronExecutor(config.Spec{}, reader)
	result, err := executor.Execute(t.Context(), routing.Request{
		ToolName: "cron_job_list", Payload: `{"job_id":"one","stack":"prod","service":"backup"}`,
	})
	require.NoError(t, err)
	assert.Contains(t, result, `"job_id":"one"`)
	assert.Contains(t, result, `"service":"backup"`)
	assert.Contains(t, result, `"blocked":true`)
	assert.Contains(t, result, `"effective_tz":"UTC"`)
	assert.Contains(t, result, "image mapping unknown")
	assert.NotContains(t, result, "test_backup")

	fuzzyResult, err := executor.Execute(t.Context(), routing.Request{
		ToolName: "cron_job_list", Payload: `{"service":"postgres"}`,
	})
	require.NoError(t, err)
	assert.Contains(t, fuzzyResult, `"job_id":"three"`)
	assert.Contains(t, fuzzyResult, `"service":"infra-postgres18-backup"`)
	assert.NotContains(t, fuzzyResult, "prod_backup")
}

func TestCronRunListPreservesCoverageOnEmptyPage(t *testing.T) {
	reader := cronmock.NewMockReader(gomock.NewController(t))
	from := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	field, empty := "note", ""
	reader.EXPECT().ListRuns(gomock.Any(), domain.ListRunsQuery{
		JobID: "job", StackName: "prod", ServiceName: "prod_backup",
		Statuses: []string{"succeeded"}, TriggerSources: []string{"scheduler"}, From: &from,
		ArtifactsQuery: domain.ArtifactsQuery{FieldName: &field, FieldValue: &empty, Cursor: "cursor", PageSize: 1},
	}).Return(domain.ListRunsResult{
		ScheduleGaps: []domain.ScheduleGap{{JobID: "job", Reason: "binding_changed"}},
		Coverage:     &domain.Coverage{UnmappedJobs: 1, IncompleteObservations: 2, PendingCollections: 1},
	}, nil)
	request := `{"job_id":"job","stack_name":"prod","service_name":"prod_backup","statuses":["succeeded"],` +
		`"trigger_sources":["scheduler"],"from":"2026-12-12T08:00:00Z","field_name":"note","field_value":"",` +
		`"cursor":"cursor","page_size":1}`
	result, err := cronExecutor(config.Spec{}, reader).Execute(t.Context(), routing.Request{ToolName: "cron_run_list", Payload: request})
	require.NoError(t, err)
	assert.Contains(t, result, `"runs":[]`)
	assert.Contains(t, result, `"incomplete_observations":2`)
	assert.Contains(t, result, `"pending_collections":1`)
	assert.Contains(t, result, `"reason":"binding_changed"`)
}

func TestCronRunToolsArtifactPaging(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := cronmock.NewMockReader(ctrl)
	run := domain.Run{RunID: "run-1", JobID: "job", TriggerSource: "manual", Status: "succeeded",
		CollectionStatus: "collected", SpecSummary: &domain.SpecSummary{OutputFields: []string{"status"}}}
	executor := cronExecutor(config.Spec{}, reader)
	reader.EXPECT().ListRuns(gomock.Any(), domain.ListRunsQuery{}).
		Return(domain.ListRunsResult{Runs: []domain.Run{run}, NextCursor: "next-run"}, nil)
	result, err := executor.Execute(t.Context(), routing.Request{ToolName: "cron_run_list", Payload: `{}`})
	require.NoError(t, err)
	assert.NotContains(t, result, `"url":`)
	assert.Contains(t, result, `"artifact_summary":{"collection_status":"collected"`)
	assert.Contains(t, result, `"next_cursor":"next-run"`)

	reader.EXPECT().GetRun(gomock.Any(), "run-1").Return(domain.RunDetails{
		Run: &run, Tasks: []domain.RunTask{{TaskID: "task-1"}}, OriginalRun: &domain.Run{RunID: "original"},
		Artifacts: []domain.Artifact{{ArtifactID: "first-page-only"}},
	}, nil)
	name, value := "status", "done"
	reader.EXPECT().ListRunArtifacts(gomock.Any(), "run-1", domain.ArtifactsQuery{
		FieldName: &name, FieldValue: &value, Cursor: "next-artifact",
	}).Return(domain.ListArtifactsResult{Artifacts: []domain.Artifact{
		{ArtifactID: "artifact-2", TaskID: "task-1", Stream: "stdout",
			Fields:          map[string]domain.ArtifactValue{"status": {Type: "string", Value: "done"}},
			SanitizedSource: "untrusted artifact canary"},
	}, NextCursor: "next-page"}, nil)
	result, err = executor.Execute(t.Context(), routing.Request{ToolName: "cron_run_get",
		Payload: `{"run_id":"run-1","artifacts_cursor":"next-artifact","field_name":"status","field_value":"done"}`})
	require.NoError(t, err)
	var payload struct {
		Count     int               `json:"artifact_page_count"`
		Artifacts []domain.Artifact `json:"artifacts"`
	}
	require.NoError(t, json.Unmarshal([]byte(result), &payload))
	assert.NotContains(t, result, `"url":`)
	assert.Equal(t, 1, payload.Count)
	require.Len(t, payload.Artifacts, 1)
	assert.Equal(t, "task-1", payload.Artifacts[0].TaskID)
	assert.Equal(t, "stdout", payload.Artifacts[0].Stream)
	assert.Contains(t, result, `"artifacts_next_cursor":"next-page"`)
	assert.Contains(t, result, "untrusted workload data")
	assert.Contains(t, result, `"original_run":{"run_id":"original"`)
	assert.NotContains(t, result, "first-page-only")
}

func TestCronReadToolsRejectInvalidQueries(t *testing.T) {
	reader := cronmock.NewMockReader(gomock.NewController(t))
	executor := cronExecutor(config.Spec{}, reader)
	for _, tt := range []struct{ tool, payload string }{
		{"cron_run_get", `{"run_id":" "}`},
		{"cron_run_get", `{"run_id":"run","field_value":"unpaired"}`},
		{"cron_run_list", `{"page_size":0}`},
		{"cron_run_list", `{"from":"yesterday"}`},
		{"cron_run_list", `{"field_name":"flag","field_value":"no","field_type":"boolean"}`},
	} {
		_, err := executor.Execute(t.Context(), routing.Request{ToolName: tt.tool, Payload: tt.payload})
		assert.Error(t, err)
	}
}

func TestCronJobStartTool(t *testing.T) {
	t.Run("omitted when launcher is nil", func(t *testing.T) {
		executor := NewExecutor(Dependencies{Metrics: metrics.NopMCP{}})
		for _, def := range executor.Definitions() {
			assert.NotEqual(t, config.AssistantToolNameCronJobStart, def.Name)
		}
	})

	t.Run("definition flags and tracing", func(t *testing.T) {
		launcher := cronmock.NewMockLauncher(gomock.NewController(t))
		executor := NewExecutor(Dependencies{
			Metrics:      metrics.NopMCP{},
			Cron:         launcher,
			CronLauncher: launcher,
		})
		var found *routing.ToolDefinition
		for i := range executor.Definitions() {
			if executor.Definitions()[i].Name == config.AssistantToolNameCronJobStart {
				found = &executor.Definitions()[i]
				break
			}
		}
		require.NotNil(t, found)
		assert.True(t, found.Writable)
		assert.True(t, found.Terminal)
		assert.Empty(t, found.Category)
		assert.False(t, toolResultCanBeTraced(string(found.Name)))
	})

	for _, tt := range []struct {
		name           string
		userName       string
		payload        string
		setup          func(*cronmock.MockLauncher)
		wantResult     *CronJobStartResult
		wantErr        string
		wantErrKind    error
		wantBlockingID string
	}{
		{
			name:     "stacked service with user ignores base path",
			userName: " alice ",
			payload: `{"job_id":"job-1","stack":"prod","service":"backup","service_name":"prod_backup",` +
				`"service_id":"svc-1","idempotency_key":"key-1"}`,
			setup: func(m *cronmock.MockLauncher) {
				m.EXPECT().StartServiceRun(gomock.Any(), "svc-1", "alice", "key-1").Return("run-1", nil)
			},
			wantResult: &CronJobStartResult{
				RunID: "run-1", JobID: "job-1", Stack: "prod", Service: "backup",
				ServiceName: "prod_backup", HistoryURL: "/realtime?cronHistory=1&service=backup&stack=prod",
			},
		},
		{
			name:     "standalone service without user or base path",
			userName: "",
			payload: `{"job_id":"job-2","service":"nightly","service_name":"nightly",` +
				`"service_id":"svc-2","idempotency_key":"key-2"}`,
			setup: func(m *cronmock.MockLauncher) {
				m.EXPECT().StartServiceRun(gomock.Any(), "svc-2", "", "key-2").Return("run-2", nil)
			},
			wantResult: &CronJobStartResult{
				RunID: "run-2", JobID: "job-2", Service: "nightly",
				ServiceName: "nightly", HistoryURL: "/realtime?cronHistory=1&service=nightly",
			},
		},
		{
			name:    "controller conflict error preserved",
			payload: `{"job_id":"job-1","service":"backup","service_id":"svc-1","idempotency_key":"key-3"}`,
			setup: func(m *cronmock.MockLauncher) {
				m.EXPECT().StartServiceRun(gomock.Any(), "svc-1", "", "key-3").Return("", &domain.OperationError{
					Kind: domain.ErrConflict, Reason: "RUNNING", BlockingRunID: "run-old", Message: "already running",
				})
			},
			wantErrKind:    domain.ErrConflict,
			wantBlockingID: "run-old",
		},
		{
			name:    "missing service id",
			payload: `{"service":"backup","idempotency_key":"key-4"}`,
			wantErr: "service_id is required",
		},
		{
			name:    "missing service name",
			payload: `{"service_id":"svc-1","idempotency_key":"key-5"}`,
			wantErr: "service is required",
		},
		{
			name:    "missing idempotency key",
			payload: `{"service":"backup","service_id":"svc-1"}`,
			wantErr: "idempotency_key is required",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			launcher := cronmock.NewMockLauncher(gomock.NewController(t))
			if tt.setup != nil {
				tt.setup(launcher)
			}
			executor := NewExecutor(Dependencies{
				Metrics:      metrics.NopMCP{},
				Spec:         config.Spec{Web: config.WebSpec{BasePath: "/swarm"}},
				Cron:         launcher,
				CronLauncher: launcher,
			})
			ctx := t.Context()
			if tt.userName != "" {
				ctx = security.ContextWithUser(ctx, security.User{Name: tt.userName})
			}
			raw, err := executor.Execute(ctx, routing.Request{
				ToolName: string(config.AssistantToolNameCronJobStart),
				Payload:  tt.payload,
			})
			if tt.wantResult != nil {
				require.NoError(t, err)
				var got CronJobStartResult
				require.NoError(t, json.Unmarshal([]byte(raw), &got))
				assert.Equal(t, *tt.wantResult, got)
				return
			}
			require.Error(t, err)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
			}
			if tt.wantErrKind != nil {
				assert.ErrorIs(t, err, tt.wantErrKind)
				var opErr *domain.OperationError
				require.ErrorAs(t, err, &opErr)
				assert.Equal(t, tt.wantBlockingID, opErr.BlockingRunID)
			}
		})
	}
}
