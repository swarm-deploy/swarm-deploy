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
					return msg.ToolCallID == "get" && strings.Contains(msg.Content, "/swarm/cron/runs/run-1")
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
	service := NewService(Config{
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
