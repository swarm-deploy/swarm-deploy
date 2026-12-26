package chat

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain/cronmock"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestCronToolsThroughChatRespectAllowlistAndCache(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := cronmock.NewMockReader(ctrl)
	reader.EXPECT().GetRun(gomock.Any(), "run-1").Return(domain.RunDetails{
		Run: &domain.Run{RunID: "run-1", Status: "succeeded"},
	}, nil)
	allowlist := []string{"cron_run_get"}
	spec := config.Spec{Assistant: config.AssistantSpec{Tools: allowlist}, Web: config.WebSpec{BasePath: "/swarm"}}
	executor := tools.NewExecutor(tools.Dependencies{
		Metrics: metrics.NopMCP{},
		Spec:    spec,
		Cron:    reader,
	})
	completer := assistantdomain.NewMockCompleter(ctrl)
	call := func(id, name, args string) assistantdomain.CompletionResponse {
		return assistantdomain.CompletionResponse{ToolCalls: []assistantdomain.ModelToolCall{{ID: id, Name: name, Arguments: args}}}
	}
	step := 0
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Times(5).
		DoAndReturn(func(_ context.Context, req assistantdomain.CompletionRequest) (assistantdomain.CompletionResponse, error) {
			step++
			attached := func(name string) bool {
				return slices.ContainsFunc(req.Tools, func(tool assistantdomain.ModelTool) bool { return tool.Name == name })
			}
			assert.False(t, attached("cron_job_list"))
			assert.False(t, attached("cron_run_list"))
			switch step {
			case 1:
				assert.False(t, attached("cron_run_get"))
				assert.True(t, attached(engine.ToolLoadToolName))
				assert.Contains(t, req.Messages[0].Content, "cron_run_get")
				assert.NotContains(t, req.Messages[0].Content, "cron_run_list")
				assert.NotContains(t, req.Messages[0].Content, "cron_job_list")
				return call("forbidden-load", engine.ToolLoadToolName, `{"names":["cron_job_list"]}`), nil
			case 2:
				assert.False(t, attached("cron_run_get"))
				return call("load", engine.ToolLoadToolName, `{"names":["cron"]}`), nil
			case 3:
				assert.True(t, attached("cron_run_get"))
				return call("get", "cron_run_get", `{"run_id":"run-1"}`), nil
			case 4:
				assert.True(t, slices.ContainsFunc(req.Messages, func(msg assistantdomain.ModelMessage) bool {
					return msg.ToolCallID == "get" && strings.Contains(msg.Content, `"run_id":"run-1"`)
				}))
				return assistantdomain.CompletionResponse{Content: "Run succeeded."}, nil
			case 5:
				assert.True(t, attached("cron_run_get"))
				return assistantdomain.CompletionResponse{Content: "The result is unchanged."}, nil
			default:
				t.Errorf("unexpected model completion %d", step)
				return assistantdomain.CompletionResponse{}, nil
			}
		})
	history := assistantrepository.NewConversationHistoryRepository(testutil.OpenSQLite(t))
	service := newTestChatService(Config{
		Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, Enabled: true, ModelName: "test-model",
		MaxTokens: 200, ConversationInMemoryTTL: time.Hour, ConversationHistory: history, AllowedTools: allowlist,
	}, newTestConversationStorage(), serviceStore(t, nil), completer, executor,
		&dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	first := service.Chat(t.Context(), assistantdomain.ChatRequest{Message: "Inspect Cron run run-1."})
	require.Equal(t, assistantdomain.StatusCompleted, first.Status, first.ErrorMessage)
	second := service.Chat(t.Context(), assistantdomain.ChatRequest{
		ConversationID: first.ConversationID,
		Message:        "Summarize it again.",
	})
	require.Equal(t, assistantdomain.StatusCompleted, second.Status, second.ErrorMessage)
}

func TestCronJobStartThroughChat(t *testing.T) {
	for _, test := range []struct {
		name       string
		web        config.WebSpec
		historyURL string
	}{
		{
			name:       "relative export includes the mount path",
			web:        config.WebSpec{BasePath: "/infrastructure/swarm"},
			historyURL: "/infrastructure/swarm/realtime?cronHistory=1&cronRun=run-77&service=backup&stack=prod",
		},
		{
			name:       "export includes the public URL at the root",
			web:        config.WebSpec{Origin: "https://swarm.example", BasePath: "/"},
			historyURL: "https://swarm.example/realtime?cronHistory=1&cronRun=run-77&service=backup&stack=prod",
		},
		{
			name:       "export includes the public URL under the mount path",
			web:        config.WebSpec{Origin: "https://swarm.example:8443", BasePath: "/infrastructure/swarm"},
			historyURL: "https://swarm.example:8443/infrastructure/swarm/realtime?cronHistory=1&cronRun=run-77&service=backup&stack=prod",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			launcher := cronmock.NewMockLauncher(ctrl)
			launcher.EXPECT().ListJobs(gomock.Any()).Return(domain.ListJobsResult{Jobs: []domain.Job{{
				JobID: "job-1", StackName: "prod", ServiceName: "prod_backup",
				CurrentServiceID: "svc-1", ServiceExists: true,
				ScheduleExpr: "0 * * * *", EffectiveTZ: "UTC",
			}}}, nil)
			launcher.EXPECT().StartServiceRun(gomock.Any(), "svc-1", "", gomock.Not("")).Return("run-77", nil)

			executor := tools.NewExecutor(tools.Dependencies{
				Metrics:      metrics.NopMCP{},
				Spec:         config.Spec{Web: test.web},
				Cron:         launcher,
				CronLauncher: launcher,
			})
			completer := assistantdomain.NewMockCompleter(ctrl)
			completer.EXPECT().Complete(gomock.Any(), gomock.Any()).
				Return(assistantdomain.CompletionResponse{ToolCalls: []assistantdomain.ModelToolCall{{
					ID:        "prepare-1",
					Name:      engine.OperationPrepareToolName,
					Arguments: `{"type":"cron_job_start","stack":"prod","service":"backup"}`,
				}}}, nil)

			history := assistantrepository.NewConversationHistoryRepository(testutil.OpenSQLite(t))
			links := weblinks.NewRouter(test.web.Origin, test.web.BasePath)
			texts := testAssistantTexts(t, "en")
			renderer, err := NewMarkdownRenderer(texts.Text, time.UTC, links)
			require.NoError(t, err)
			service := newTestChatService(Config{
				Localizer: texts, SystemTimezone: time.UTC, Enabled: true, ModelName: "test-model",
				MarkdownRenderer: renderer,
				MaxTokens:        200, ConversationInMemoryTTL: time.Hour, ConversationHistory: history, CronJobs: launcher,
			}, newTestConversationStorage(), serviceStore(t, nil), completer, executor,
				&dispatcher.NopDispatcher{}, metrics.NopAssistant{})

			first := service.Chat(t.Context(), assistantdomain.ChatRequest{Message: "Start Cron job prod/backup."})
			require.Equal(t, assistantdomain.StatusCompleted, first.Status, first.ErrorMessage)
			assert.Contains(t, first.Answer, "prod/backup")
			assert.Contains(t, first.Answer, "0 * * * *")

			second := service.Chat(t.Context(), assistantdomain.ChatRequest{
				ConversationID: first.ConversationID,
				Message:        "yes",
			})
			require.Equal(t, assistantdomain.StatusCompleted, second.Status, second.ErrorMessage)
			assert.Empty(t, first.Navigation)
			assert.NotContains(t, second.Answer, "run-77")
			assert.NotContains(t, second.Answer, "realtime")
			polled := service.Chat(t.Context(), assistantdomain.ChatRequest{
				ConversationID: first.ConversationID, RequestID: second.RequestID,
			})
			assert.Equal(t, second, polled)
			assert.Equal(t, []assistantdomain.Navigation{{
				Type: "cron_history", Stack: "prod", Service: "backup", RunID: "run-77",
			}}, second.Navigation)
			saved, found, err := service.GetChat(t.Context(), first.ConversationID)
			require.NoError(t, err)
			require.True(t, found)
			require.Len(t, saved.Messages, 4)
			assert.Equal(t, second.Navigation, saved.Messages[3].Navigation)
			assert.Equal(t, second.Answer, saved.Messages[3].Content)
			md, err := service.ExportChatMarkdown(t.Context(), first.ConversationID)
			require.NoError(t, err)
			assert.Contains(t, md, "[Run history]("+test.historyURL+") · Run ID: `run-77`")
		})
	}

	t.Run("read-only chat blocks cron_job_start", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		launcher := cronmock.NewMockLauncher(ctrl)
		executor := tools.NewExecutor(tools.Dependencies{
			Metrics:      metrics.NopMCP{},
			Cron:         launcher,
			CronLauncher: launcher,
		})
		completer := assistantdomain.NewMockCompleter(ctrl)
		completer.EXPECT().Complete(gomock.Any(), gomock.Any()).
			Return(assistantdomain.CompletionResponse{ToolCalls: []assistantdomain.ModelToolCall{{
				ID:        "blocked-1",
				Name:      engine.OperationBlockedToolName,
				Arguments: `{"type":"cron_job_start"}`,
			}}}, nil)

		history := assistantrepository.NewConversationHistoryRepository(testutil.OpenSQLite(t))
		service := newTestChatService(Config{
			Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, Enabled: true, ModelName: "test-model",
			MaxTokens: 200, ConversationInMemoryTTL: time.Hour, ConversationHistory: history, CronJobs: launcher,
		}, newTestConversationStorage(), serviceStore(t, nil), completer, executor,
			&dispatcher.NopDispatcher{}, metrics.NopAssistant{})

		response := service.Chat(t.Context(), assistantdomain.ChatRequest{
			Message:  "Start Cron job prod/backup.",
			ReadOnly: true,
		})
		require.Equal(t, assistantdomain.StatusCompleted, response.Status, response.ErrorMessage)
		assert.Contains(t, strings.ToLower(response.Answer), "read-only")
	})

	t.Run("allowlist excludes cron_job_start when omitted", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		launcher := cronmock.NewMockLauncher(ctrl)
		allowlist := []string{string(config.AssistantToolNameCronJobList)}
		spec := config.Spec{Assistant: config.AssistantSpec{Tools: allowlist}}
		executor := tools.NewExecutor(tools.Dependencies{
			Metrics:      metrics.NopMCP{},
			Spec:         spec,
			Cron:         launcher,
			CronLauncher: launcher,
		})
		completer := assistantdomain.NewMockCompleter(ctrl)
		completer.EXPECT().Complete(gomock.Any(), gomock.Any()).
			Return(assistantdomain.CompletionResponse{Content: "cron_job_start is disabled."}, nil)

		history := assistantrepository.NewConversationHistoryRepository(testutil.OpenSQLite(t))
		service := newTestChatService(Config{
			Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, Enabled: true, ModelName: "test-model",
			MaxTokens: 200, ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
			AllowedTools: allowlist, CronJobs: launcher,
		}, newTestConversationStorage(), serviceStore(t, nil), completer, executor,
			&dispatcher.NopDispatcher{}, metrics.NopAssistant{})

		response := service.Chat(t.Context(), assistantdomain.ChatRequest{Message: "Start Cron job prod/backup."})
		require.Equal(t, assistantdomain.StatusCompleted, response.Status, response.ErrorMessage)
		assert.Equal(t, "cron_job_start is disabled.", response.Answer)
	})
}
