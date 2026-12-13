package tools

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain/cronmock"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func cronExecutor(spec config.Spec, reader CronReader) *Executor {
	return NewExecutor(&resources.Module{}, nil, &gitops.Module{}, nil, nil, nil, &alertmanagement.Module{},
		&event.Module{}, &swarm.Swarm{}, nil, nil, nil, nil, nil,
		metrics.NewGroup(metrics.CreateGroupParams{}).MCP, spec, nil, nil, reader)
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
	reader.EXPECT().ListJobs(gomock.Any()).Return(domain.ListJobsResult{Jobs: []domain.Job{
		{JobID: "one", StackName: "prod", ServiceName: "prod_backup", EffectiveTZ: "UTC", Blocked: true},
		{JobID: "two", StackName: "test", ServiceName: "test_backup", MappingError: "invalid_mapping"},
	}}, nil)
	executor := cronExecutor(config.Spec{}, reader)
	result, err := executor.Execute(t.Context(), routing.Request{
		ToolName: "cron_job_list", Payload: `{"job_id":"one","stack":"prod","service":"backup"}`,
	})
	require.NoError(t, err)
	assert.Contains(t, result, `"job_id":"one"`)
	assert.Contains(t, result, `"blocked":true`)
	assert.Contains(t, result, `"effective_tz":"UTC"`)
	assert.Contains(t, result, "image mapping unknown")
	assert.NotContains(t, result, "test_backup")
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

func TestCronRunToolsURLsAndArtifactPaging(t *testing.T) {
	for _, tt := range []struct{ basePath, url string }{
		{"/", "/cron/runs/run-1"}, {"/deploy", "/deploy/cron/runs/run-1"},
	} {
		t.Run(tt.basePath, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			reader := cronmock.NewMockReader(ctrl)
			run := domain.Run{RunID: "run-1", JobID: "job", TriggerSource: "manual", Status: "succeeded",
				CollectionStatus: "collected", SpecSummary: &domain.SpecSummary{OutputFields: []string{"status"}}}
			spec := config.Spec{Web: config.WebSpec{BasePath: tt.basePath}}
			executor := cronExecutor(spec, reader)
			reader.EXPECT().ListRuns(gomock.Any(), domain.ListRunsQuery{}).
				Return(domain.ListRunsResult{Runs: []domain.Run{run}, NextCursor: "next-run"}, nil)
			result, err := executor.Execute(t.Context(), routing.Request{ToolName: "cron_run_list", Payload: `{}`})
			require.NoError(t, err)
			assert.Contains(t, result, `"url":"`+tt.url+`"`)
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
				URL       string            `json:"url"`
				Count     int               `json:"artifact_page_count"`
				Artifacts []domain.Artifact `json:"artifacts"`
			}
			require.NoError(t, json.Unmarshal([]byte(result), &payload))
			assert.Equal(t, tt.url, payload.URL)
			assert.Equal(t, 1, payload.Count)
			require.Len(t, payload.Artifacts, 1)
			assert.Equal(t, "task-1", payload.Artifacts[0].TaskID)
			assert.Equal(t, "stdout", payload.Artifacts[0].Stream)
			assert.Contains(t, result, `"artifacts_next_cursor":"next-page"`)
			assert.Contains(t, result, "untrusted workload data")
			assert.Contains(t, result, `"original_run":{"run_id":"original"`)
			assert.NotContains(t, result, "first-page-only")
		})
	}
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
