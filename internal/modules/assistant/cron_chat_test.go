package assistant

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
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain/cronmock"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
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
	executor := tools.NewExecutor(&resources.Module{}, nil, &gitops.Module{}, nil, nil, nil, &alertmanagement.Module{},
		&event.Module{}, &swarm.Swarm{}, nil, nil, nil, nil, nil, metrics.NewGroup(metrics.CreateGroupParams{}).MCP,
		spec, nil, nil, reader)
	completer := llm.NewMockCompleter(ctrl)
	call := func(id, name, args string) llm.CompletionResponse {
		return llm.CompletionResponse{ToolCalls: []llm.ToolCall{{ID: id, Name: name, Arguments: args}}}
	}
	step := 0
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Times(5).
		DoAndReturn(func(_ context.Context, req llm.CompletionRequest) (llm.CompletionResponse, error) {
			step++
			attached := func(name string) bool {
				return slices.ContainsFunc(req.Tools, func(tool llm.Tool) bool { return tool.Name == name })
			}
			assert.False(t, attached("cron_job_list"))
			assert.False(t, attached("cron_run_list"))
			switch step {
			case 1:
				assert.False(t, attached("cron_run_get"))
				assert.True(t, attached(toolLoadName))
				assert.Contains(t, req.Messages[0].Content, "cron_run_get")
				assert.NotContains(t, req.Messages[0].Content, "cron_run_list")
				assert.NotContains(t, req.Messages[0].Content, "cron_job_list")
				return call("forbidden-load", toolLoadName, `{"names":["cron_job_list"]}`), nil
			case 2:
				assert.False(t, attached("cron_run_get"))
				return call("load", toolLoadName, `{"names":["cron"]}`), nil
			case 3:
				assert.True(t, attached("cron_run_get"))
				return call("get", "cron_run_get", `{"run_id":"run-1"}`), nil
			case 4:
				assert.True(t, slices.ContainsFunc(req.Messages, func(msg llm.Message) bool {
					return msg.ToolCallID == "get" && strings.Contains(msg.Content, "/swarm/cron/runs/run-1")
				}))
				return llm.CompletionResponse{Content: "Run succeeded."}, nil
			case 5:
				assert.True(t, attached("cron_run_get"))
				return llm.CompletionResponse{Content: "The result is unchanged."}, nil
			default:
				t.Errorf("unexpected model completion %d", step)
				return llm.CompletionResponse{}, nil
			}
		})
	history := conversation.NewSQLHistoryStorage(testutil.OpenSQLite(t))
	service, err := NewService(t.Context(), Config{
		Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, Enabled: true, ModelName: "test-model",
		MaxTokens: 200, ConversationInMemoryTTL: time.Hour, ConversationHistory: history, AllowedTools: allowlist,
	}, serviceStore(t, nil), newRAGRepository(t), completer, llm.NewMockEmbedder(ctrl), executor,
		&dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	require.NoError(t, err)
	first := service.Chat(t.Context(), ChatRequest{Message: "Inspect Cron run run-1."})
	require.Equal(t, StatusCompleted, first.Status, first.ErrorMessage)
	service.graph.loadedTools.add(first.ConversationID, []string{"cron_run_list"})
	second := service.Chat(t.Context(), ChatRequest{ConversationID: first.ConversationID, Message: "Summarize it again."})
	require.Equal(t, StatusCompleted, second.Status, second.ErrorMessage)
}
