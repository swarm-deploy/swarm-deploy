package operations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
)

func testOpsTexts(t *testing.T, locale string) *texts.Localizer {
	t.Helper()
	localizer, err := texts.New(locale)
	require.NoError(t, err)
	return localizer
}

func TestFinalizeTerminalServiceActionResult(t *testing.T) {
	testCases := []struct {
		name           string
		locale         string
		toolName       string
		toolResult     string
		answerContains []string
	}{
		{
			name:       "restart with an unrecognized warning",
			locale:     "en",
			toolName:   string(config.AssistantToolNameServiceRestartTrigger),
			toolResult: `{"stack":"infra","service":"postgres","replicas":1,"warning":"audit unavailable"}`,
			answerContains: []string{
				"restart completed successfully", `stack "infra"`, `service "postgres"`, "current replicas: 1",
				"Warning: audit unavailable",
			},
		},
		{
			name:       "replicas",
			locale:     "en",
			toolName:   string(config.AssistantToolNameServiceReplicasSet),
			toolResult: `{"stack":"core","service":"api","replicas":4}`,
			answerContains: []string{
				"replicas updated successfully", `stack "core"`, `service "api"`, "replicas set to 4",
			},
		},
		{
			name:       "replicas with an audit warning in Russian",
			locale:     "ru",
			toolName:   string(config.AssistantToolNameServiceReplicasSet),
			toolResult: `{"stack":"core","service":"api","replicas":4,"warning":"audit_event_not_persisted"}`,
			answerContains: []string{
				`Число реплик сервиса "api" в стеке "core" изменено на 4.`,
				"Предупреждение: не удалось сохранить событие аудита.",
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			answer, err := FinalizeTerminalToolResult(
				testOpsTexts(t, testCase.locale), testCase.toolName, testCase.toolResult,
			)
			require.NoError(t, err)
			assert.NotEqual(t, testCase.toolResult, answer.Text, "raw JSON must not be returned")
			for _, expected := range testCase.answerContains {
				assert.Contains(t, answer.Text, expected)
			}
		})
	}
}

func TestFinalizeGitPublicationArtifacts(t *testing.T) {
	testCases := []struct {
		name      string
		toolName  string
		result    string
		wantText  string
		artifacts []domain.Artifact
	}{
		{
			name:     "pull request and branch",
			toolName: string(config.AssistantToolNameServiceSelfHealEnable),
			result: `{"branch":"prod-api-enable-self-heal",` +
				`"branchUrl":"https://example.com/tree/prod-api-enable-self-heal",` +
				`"mergeRequestUrl":"https://example.com/pull/42","pullRequestNumber":42}`,
			wantText: "Published the service self-heal proposal to Git.",
			artifacts: []domain.Artifact{
				{
					Type:  domain.ArtifactTypePullRequest,
					Label: "PR #42",
					URL:   "https://example.com/pull/42",
				},
				{
					Type:  domain.ArtifactTypeGitBranch,
					Label: "prod-api-enable-self-heal",
					URL:   "https://example.com/tree/prod-api-enable-self-heal",
				},
			},
		},
		{
			name:     "pull request failed",
			toolName: string(config.AssistantToolNameServiceImagePin),
			result: `{"branch":"prod-api-pin-image","pullRequestFailed":true,` +
				`"pullRequestError":"GitHub API returned 422: validation failed"}`,
			wantText: "The branch was pushed, but GitHub could not open the pull request. " +
				"Reason: GitHub API returned 422: validation failed",
			artifacts: []domain.Artifact{
				{Type: domain.ArtifactTypeGitBranch, Label: "prod-api-pin-image"},
			},
		},
		{
			name:     "already applied",
			toolName: string(config.AssistantToolNameServiceImagePin),
			result:   `{"alreadyPinned":true}`,
			wantText: "No new branch was created.",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			result, err := FinalizeTerminalToolResult(
				testOpsTexts(t, "en"), testCase.toolName, testCase.result,
			)
			require.NoError(t, err)
			assert.Contains(t, result.Text, testCase.wantText)
			for index := range result.Artifacts {
				assert.NotEmpty(t, result.Artifacts[index].ID)
				result.Artifacts[index].ID = ""
			}
			assert.Equal(t, testCase.artifacts, result.Artifacts)
		})
	}
}

func TestFinalizeCronJobStartResult(t *testing.T) {
	testCases := []struct {
		name           string
		locale         string
		result         string
		answerContains []string
	}{
		{
			name:   "stacked english",
			locale: "en",
			result: `{"run_id":"run-1","job_id":"job-1","stack":"prod","service":"backup",` +
				`"service_name":"prod_backup","history_url":"/swarm/realtime?cronHistory=1&service=backup&stack=prod"}`,
			answerContains: []string{
				"run-1", "`prod/backup`", "[Open run history](/swarm/realtime?cronHistory=1&service=backup&stack=prod)",
			},
		},
		{
			name:   "standalone russian",
			locale: "ru",
			result: `{"run_id":"run-2","job_id":"job-2","service":"nightly",` +
				`"service_name":"nightly","history_url":"/realtime?cronHistory=1&service=nightly"}`,
			answerContains: []string{
				"run-2", "`nightly`", "[Открыть историю запусков](/realtime?cronHistory=1&service=nightly)",
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			answer, err := FinalizeTerminalToolResult(
				testOpsTexts(t, tc.locale), string(config.AssistantToolNameCronJobStart), tc.result,
			)
			require.NoError(t, err)
			for _, substr := range tc.answerContains {
				assert.Contains(t, answer.Text, substr)
			}
		})
	}
}

func TestFinalizeTerminalToolResultRejectsRawOrIncompletePayload(t *testing.T) {
	testCases := []struct {
		name     string
		toolName string
		result   string
	}{
		{name: "unknown tool", toolName: "unknown", result: `{}`},
		{name: "invalid json", toolName: string(config.AssistantToolNameServiceRestartTrigger), result: `invalid`},
		{
			name:     "missing stack",
			toolName: string(config.AssistantToolNameServiceRestartTrigger),
			result:   `{"service":"api","replicas":1}`,
		},
		{
			name:     "missing service",
			toolName: string(config.AssistantToolNameServiceReplicasSet),
			result:   `{"stack":"core","replicas":1}`,
		},
		{
			name:     "cron start missing run_id",
			toolName: string(config.AssistantToolNameCronJobStart),
			result:   `{"service":"backup","history_url":"/realtime?cronHistory=1&service=backup"}`,
		},
		{
			name:     "cron start missing service",
			toolName: string(config.AssistantToolNameCronJobStart),
			result:   `{"run_id":"run-1","history_url":"/realtime?cronHistory=1&service=backup"}`,
		},
		{
			name:     "cron start missing history_url",
			toolName: string(config.AssistantToolNameCronJobStart),
			result:   `{"run_id":"run-1","service":"backup"}`,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			answer, err := FinalizeTerminalToolResult(
				testOpsTexts(t, "en"), testCase.toolName, testCase.result,
			)
			require.Error(t, err)
			assert.True(t, strings.TrimSpace(answer.Text) == "")
		})
	}
}
