package operations

import (
	"encoding/json/v2"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	crondomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain/cronmock"
	"go.uber.org/mock/gomock"
)

func newCronOpsTestFlow(
	t *testing.T,
	locale string,
	cronJobs crondomain.Reader,
	toolsExec routing.Executor,
	allowed map[string]struct{},
) *Flow {
	t.Helper()
	return NewFlow(
		Config{
			Localizer:      testOpsTexts(t, locale),
			SystemTimezone: time.UTC,
			PendingTTL:     time.Hour,
			CronJobs:       cronJobs,
		},
		nil,
		testServiceStore(t, nil),
		toolsExec,
		guard.NewInjectionChecker(),
		allowed,
	)
}

func cronOpsToolDefinitions() []routing.ToolDefinition {
	return append(opsTestToolDefinitions(), routing.ToolDefinition{
		Name: config.AssistantToolNameCronJobStart, Writable: true, Terminal: true,
	})
}

func TestCronJobStartResolutionAndPreChecks(t *testing.T) {
	sampleJobs := []crondomain.Job{
		{
			JobID: "job-prod-backup", StackName: "prod", ServiceName: "prod_backup",
			CurrentServiceID: "svc-prod", ServiceExists: true,
			ScheduleExpr: "0 2 * * *", EffectiveTZ: "Europe/Moscow",
		},
		{
			JobID: "job-staging-backup", StackName: "staging", ServiceName: "staging_backup",
			CurrentServiceID: "svc-staging", ServiceExists: true,
			ScheduleExpr: "0 3 * * *", EffectiveTZ: "UTC",
		},
		{
			JobID: "job-old-nightly", ServiceName: "nightly",
			CurrentServiceID: "svc-old", ServiceExists: false,
		},
		{
			JobID: "job-nightly", ServiceName: "nightly",
			CurrentServiceID: "svc-nightly", ServiceExists: true,
		},
		{
			JobID: "job-pg-backup", StackName: "infra-postgres-backup",
			ServiceName: "infra-postgres-backup_infra-postgres18-backup", CurrentServiceID: "svc-pg",
			ServiceExists: true, ScheduleExpr: "0 4 * * *", EffectiveTZ: "UTC",
		},
	}

	testCases := []struct {
		name           string
		locale         string
		target         string
		jobs           []crondomain.Job
		listErr        error
		wantStage      PendingOperationStage
		wantPending    bool
		wantSelection  []string
		wantContains   []string
		wantPlanSvcID  string
		wantNav        []domain.Navigation
		allowlist      map[string]struct{}
		nilCronReader  bool
		omitDefinition bool
	}{
		{
			name:          "match by job_id",
			locale:        "en",
			target:        "job-prod-backup",
			jobs:          sampleJobs,
			wantPending:   true,
			wantStage:     PendingOperationConfirmation,
			wantPlanSvcID: "svc-prod",
			wantContains:  []string{"prod/backup", "0 2 * * *", "Europe/Moscow"},
		},
		{
			name:          "match by stack/service",
			locale:        "ru",
			target:        "staging/backup",
			jobs:          sampleJobs,
			wantPending:   true,
			wantStage:     PendingOperationConfirmation,
			wantPlanSvcID: "svc-staging",
			wantContains:  []string{"staging/backup", "0 3 * * *", "UTC"},
		},
		{
			name:          "prefers existing job over deleted job with same name and handles empty schedule",
			locale:        "en",
			target:        "nightly",
			jobs:          sampleJobs,
			wantPending:   true,
			wantStage:     PendingOperationConfirmation,
			wantPlanSvcID: "svc-nightly",
			wantContains:  []string{"nightly", "Manual runs do not shift"},
		},
		{
			name:          "ambiguous target offers selection",
			locale:        "en",
			target:        "backup",
			jobs:          sampleJobs,
			wantPending:   true,
			wantStage:     PendingOperationCollecting,
			wantSelection: []string{"prod/backup", "staging/backup"},
			wantContains:  []string{"Multiple scheduled Cron jobs"},
		},
		{
			name:          "match by stack name when stack has one cron job",
			locale:        "ru",
			target:        "infra-postgres-backup",
			jobs:          sampleJobs,
			wantPending:   true,
			wantStage:     PendingOperationConfirmation,
			wantPlanSvcID: "svc-pg",
			wantContains:  []string{"infra-postgres-backup/infra-postgres18-backup", "0 4 * * *"},
		},
		{
			name:          "match by stack slash job_id",
			locale:        "en",
			target:        "infra-postgres-backup/job-pg-backup",
			jobs:          sampleJobs,
			wantPending:   true,
			wantStage:     PendingOperationConfirmation,
			wantPlanSvcID: "svc-pg",
			wantContains:  []string{"infra-postgres-backup/infra-postgres18-backup"},
		},
		{
			name:          "match by normalized separator",
			locale:        "en",
			target:        "prod-backup",
			jobs:          sampleJobs,
			wantPending:   true,
			wantStage:     PendingOperationConfirmation,
			wantPlanSvcID: "svc-prod",
			wantContains:  []string{"prod/backup"},
		},
		{
			name:          "match by substring",
			locale:        "en",
			target:        "postgres18",
			jobs:          sampleJobs,
			wantPending:   true,
			wantStage:     PendingOperationConfirmation,
			wantPlanSvcID: "svc-pg",
			wantContains:  []string{"infra-postgres-backup/infra-postgres18-backup"},
		},
		{
			name:          "empty target offers existing jobs selection",
			locale:        "en",
			target:        "",
			jobs:          sampleJobs,
			wantPending:   true,
			wantStage:     PendingOperationCollecting,
			wantSelection: []string{"prod/backup", "staging/backup", "nightly", "infra-postgres-backup/infra-postgres18-backup"},
			wantContains:  []string{"Which scheduled Cron job"},
		},
		{
			name:         "empty target with no active jobs",
			locale:       "en",
			target:       "",
			jobs:         []crondomain.Job{{JobID: "deleted", ServiceName: "old", ServiceExists: false}},
			wantPending:  false,
			wantContains: []string{"No active Swarm service"},
		},
		{
			name:          "not found stays collecting and offers existing jobs selection",
			locale:        "en",
			target:        "unknown",
			jobs:          sampleJobs,
			wantPending:   true,
			wantStage:     PendingOperationCollecting,
			wantSelection: []string{"prod/backup", "staging/backup", "nightly", "infra-postgres-backup/infra-postgres18-backup"},
			wantContains:  []string{"No scheduled Cron job found", "unknown"},
		},
		{
			name:   "missing service stops without confirmation",
			locale: "en",
			target: "deleted",
			jobs: []crondomain.Job{{
				JobID: "deleted", StackName: "prod", ServiceName: "prod_deleted", ServiceExists: false,
			}},
			wantPending:  false,
			wantContains: []string{"prod/deleted", "no longer exists"},
		},
		{
			name:   "spec error stops without confirmation",
			locale: "en",
			target: "bad",
			jobs: []crondomain.Job{{
				JobID: "bad", StackName: "prod", ServiceName: "prod_bad",
				CurrentServiceID: "svc-bad", ServiceExists: true, SpecError: "invalid_schedule",
			}},
			wantPending:  false,
			wantContains: []string{"prod/bad", "invalid_schedule"},
		},
		{
			name:   "blocked with blocking run stops without confirmation",
			locale: "ru",
			target: "busy",
			jobs: []crondomain.Job{{
				JobID: "busy", StackName: "prod", ServiceName: "prod_busy",
				CurrentServiceID: "svc-busy", ServiceExists: true,
				Blocked: true, BlockReason: "already_running", BlockingRunID: "run-9",
			}},
			wantPending:  false,
			wantContains: []string{"prod/busy", "already_running"},
			wantNav:      []domain.Navigation{{Type: "cron_history", Stack: "prod", Service: "busy", RunID: "run-9"}},
		},
		{
			name:         "list jobs error",
			locale:       "en",
			target:       "prod/backup",
			listErr:      crondomain.ErrUnavailable,
			wantPending:  false,
			wantContains: []string{"Cron Controller is unavailable"},
		},
		{
			name:         "forbidden by allowlist",
			locale:       "en",
			target:       "prod/backup",
			allowlist:    map[string]struct{}{string(config.AssistantToolNameDate): {}},
			wantPending:  false,
			wantContains: []string{"forbidden"},
		},
		{
			name:           "forbidden when tool not registered",
			locale:         "en",
			target:         "prod/backup",
			omitDefinition: true,
			wantPending:    false,
			wantContains:   []string{"forbidden"},
		},
		{
			name:          "forbidden when cron reader nil",
			locale:        "en",
			target:        "prod/backup",
			nilCronReader: true,
			wantPending:   false,
			wantContains:  []string{"forbidden"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var reader crondomain.Reader
			if !tc.nilCronReader {
				mockReader := cronmock.NewMockReader(gomock.NewController(t))
				if len(tc.allowlist) == 0 && !tc.omitDefinition {
					mockReader.EXPECT().ListJobs(gomock.Any()).Return(crondomain.ListJobsResult{Jobs: tc.jobs}, tc.listErr)
				}
				reader = mockReader
			}
			defs := cronOpsToolDefinitions()
			if tc.omitDefinition {
				defs = opsTestToolDefinitions()
			}
			flow := newCronOpsTestFlow(t, tc.locale, reader, &fakeTools{definitions: defs}, tc.allowlist)
			turn := flow.BeginTurn("conv-1")
			reply, _ := turn.StartPending(t.Context(), OperationIntent{
				Type:   OperationCronJobStart,
				Target: tc.target,
			})
			turn.Publish()

			for _, substr := range tc.wantContains {
				assert.Contains(t, reply, substr)
			}
			assert.Equal(t, tc.wantNav, turn.Navigation())
			assert.NotContains(t, reply, "run-9")
			op, ok := flow.Pending("conv-1")
			assert.Equal(t, tc.wantPending, ok)
			if tc.wantPending {
				assert.Equal(t, tc.wantStage, op.Stage)
				if tc.wantPlanSvcID != "" {
					assert.Equal(t, tc.wantPlanSvcID, op.CronStartPlan.Request.ServiceID)
					assert.NotEmpty(t, op.CronStartPlan.Request.IdempotencyKey)
				}
			}
			if len(tc.wantSelection) > 0 {
				require.NotNil(t, turn.Selection())
				var values []string
				for _, opt := range turn.Selection().Options {
					values = append(values, opt.Value)
				}
				assert.Equal(t, tc.wantSelection, values)
			}
		})
	}
}

func TestCronJobStartConfirmationAndErrors(t *testing.T) {
	job := crondomain.Job{
		JobID: "job-1", StackName: "prod", ServiceName: "prod_backup",
		CurrentServiceID: "svc-1", ServiceExists: true,
		ScheduleExpr: "*/15 * * * *", EffectiveTZ: "UTC",
	}

	t.Run("clarify then confirm and execute", func(t *testing.T) {
		reader := cronmock.NewMockReader(gomock.NewController(t))
		reader.EXPECT().ListJobs(gomock.Any()).Return(crondomain.ListJobsResult{Jobs: []crondomain.Job{
			job,
			{
				JobID: "job-2", StackName: "staging", ServiceName: "staging_backup",
				CurrentServiceID: "svc-2", ServiceExists: true,
			},
		}}, nil).Times(2)

		var capturedReq tools.CronJobStartRequest
		toolExec := &fakeTools{
			definitions: cronOpsToolDefinitions(),
			executeFunc: func(req routing.Request) (string, error) {
				require.NoError(t, json.Unmarshal([]byte(req.Payload.(string)), &capturedReq))
				encoded, err := json.Marshal(tools.CronJobStartResult{
					RunID: "run-42", JobID: capturedReq.JobID, Stack: capturedReq.Stack,
					Service: capturedReq.Service, ServiceName: capturedReq.ServiceName,
				})
				return string(encoded), err
			},
		}
		flow := newCronOpsTestFlow(t, "en", reader, toolExec, nil)

		t1 := flow.BeginTurn("conv")
		prompt1, _ := t1.StartPending(t.Context(), OperationIntent{Type: OperationCronJobStart, Target: "backup"})
		t1.Publish()
		assert.Contains(t, prompt1, "Multiple scheduled Cron jobs")

		t2 := flow.BeginTurn("conv")
		handled, prompt2, _, err := t2.HandlePending(t.Context(), "prod/backup")
		require.NoError(t, err)
		require.True(t, handled)
		t2.Publish()
		assert.Contains(t, prompt2, "prod/backup")
		assert.Contains(t, prompt2, "*/15 * * * *")

		t3 := flow.BeginTurn("conv")
		handled, answer, _, err := t3.HandlePending(t.Context(), "yes")
		require.NoError(t, err)
		require.True(t, handled)
		assert.Equal(t, []string{string(config.AssistantToolNameCronJobStart)}, toolExec.calls)
		assert.Equal(t, "svc-1", capturedReq.ServiceID)
		assert.NotEmpty(t, capturedReq.IdempotencyKey)
		assert.NotContains(t, answer, "run-42")
		assert.Equal(t, []domain.Navigation{{Type: "cron_history", Stack: "prod", Service: "backup", RunID: "run-42"}}, t3.Navigation())

		// Subsequent bare yes must not re-run.
		t4 := flow.BeginTurn("conv")
		handled, _, _, err = t4.HandlePending(t.Context(), "yes")
		require.NoError(t, err)
		assert.False(t, handled)
	})

	t.Run("execution errors are formatted cleanly", func(t *testing.T) {
		for _, tc := range []struct {
			name         string
			execErr      error
			wantNav      []domain.Navigation
			wantContains []string
		}{
			{
				name:         "not found",
				execErr:      crondomain.ErrNotFound,
				wantContains: []string{"changed or no longer exists"},
			},
			{
				name:         "unavailable",
				execErr:      crondomain.ErrUnavailable,
				wantContains: []string{"Cron Controller is unavailable"},
			},
			{
				name: "conflict with blocking run",
				execErr: &crondomain.OperationError{
					Kind: crondomain.ErrConflict, Reason: "RUNNING", BlockingRunID: "run-99",
				},
				wantContains: []string{"prod/backup", "running"},
				wantNav:      []domain.Navigation{{Type: "cron_history", Stack: "prod", Service: "backup", RunID: "run-99"}},
			},
			{
				name: "conflict without blocking run",
				execErr: &crondomain.OperationError{
					Kind: crondomain.ErrConflict, Reason: "PREVIOUS_UNCERTAIN",
				},
				wantContains: []string{"prod/backup", "previous_uncertain"},
				wantNav:      []domain.Navigation{{Type: "cron_history", Stack: "prod", Service: "backup"}},
			},
			{
				name: "unprocessable",
				execErr: &crondomain.OperationError{
					Kind: crondomain.ErrUnprocessable, Reason: "INVALID_SCHEDULE",
				},
				wantContains: []string{"prod/backup", "invalid_schedule"},
			},
			{
				name:         "unexpected error",
				execErr:      errors.New("boom"),
				wantContains: []string{"Could not complete", "boom"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				reader := cronmock.NewMockReader(gomock.NewController(t))
				reader.EXPECT().ListJobs(gomock.Any()).Return(crondomain.ListJobsResult{Jobs: []crondomain.Job{job}}, nil)
				toolExec := &fakeTools{definitions: cronOpsToolDefinitions(), executeErr: tc.execErr}
				flow := newCronOpsTestFlow(t, "en", reader, toolExec, nil)

				t1 := flow.BeginTurn("conv")
				_, _ = t1.StartPending(t.Context(), OperationIntent{Type: OperationCronJobStart, Target: "prod/backup"})
				t1.Publish()

				t2 := flow.BeginTurn("conv")
				handled, reply, _, err := t2.HandlePending(t.Context(), "yes")
				require.NoError(t, err)
				require.True(t, handled)
				assert.Equal(t, tc.wantNav, t2.Navigation())
				assert.NotContains(t, reply, "run-99")
				for _, substr := range tc.wantContains {
					assert.Contains(t, reply, substr)
				}
			})
		}
	})
}

func TestValidateCronJobStartIntent(t *testing.T) {
	require.NoError(t, ValidateIntent(&OperationIntent{
		Type: OperationCronJobStart, Stack: "prod", Service: "backup",
	}))
	replicas := uint64(1)
	require.Error(t, ValidateIntent(&OperationIntent{
		Type: OperationCronJobStart, Target: "backup", Replicas: &replicas,
	}))
}

func TestCronJobStartLLMFallback(t *testing.T) {
	jobs := []crondomain.Job{
		{
			JobID: "job-pg", StackName: "infra-postgres-backup",
			ServiceName: "infra-postgres-backup_infra-postgres18-backup", CurrentServiceID: "svc-pg",
			ServiceExists: true, ScheduleExpr: "0 4 * * *", EffectiveTZ: "UTC",
		},
		{
			JobID: "job-prod", StackName: "prod", ServiceName: "prod_backup",
			CurrentServiceID: "svc-prod", ServiceExists: true,
		},
	}

	t.Run("resolves free-form target via LLM fallback", func(t *testing.T) {
		reader := cronmock.NewMockReader(gomock.NewController(t))
		reader.EXPECT().ListJobs(gomock.Any()).Return(crondomain.ListJobsResult{Jobs: jobs}, nil)
		resolver := &recordingCompleter{response: domain.CompletionResponse{
			Content: `{"status":"exact","candidate":"infra-postgres-backup/infra-postgres18-backup"}`,
			Usage:   domain.TokenUsage{InputTokens: 20, OutputTokens: 10, TotalTokens: 30},
		}}
		flow := NewFlow(
			Config{
				Localizer: testOpsTexts(t, "ru"), SystemTimezone: time.UTC,
				PendingTTL: time.Hour, CronJobs: reader,
			},
			resolver, testServiceStore(t, nil), &fakeTools{definitions: cronOpsToolDefinitions()},
			guard.NewInjectionChecker(), nil,
		)

		turn := flow.BeginTurn("conv-llm")
		reply, usage := turn.StartPending(t.Context(), OperationIntent{
			Type:   OperationCronJobStart,
			Target: "бэкап постгрес",
		})
		turn.Publish()

		assert.Contains(t, reply, "infra-postgres-backup/infra-postgres18-backup")
		assert.Equal(t, int64(30), usage.TotalTokens)
		op, ok := flow.Pending("conv-llm")
		require.True(t, ok)
		assert.Equal(t, PendingOperationConfirmation, op.Stage)
		assert.Equal(t, "svc-pg", op.CronStartPlan.Request.ServiceID)
	})
}
