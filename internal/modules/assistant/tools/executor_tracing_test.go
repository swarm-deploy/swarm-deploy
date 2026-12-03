package tools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/artifact"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem"
	postmortemmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/mock/gomock"
)

func TestIncidentMemoryToolResultsStayOutOfSpans(t *testing.T) {
	const sensitive = "incident-secret-canary"
	for _, name := range []config.AssistantToolName{
		config.AssistantToolNamePostmortemGet,
		config.AssistantToolNamePostmortemSearch,
		config.AssistantToolNamePostmortemGenerate,
		config.AssistantToolNameArtifactSearch,
	} {
		t.Run(string(name), func(t *testing.T) {
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(
				sdktrace.WithSpanProcessor(recorder), sdktrace.WithSampler(sdktrace.AlwaysSample()),
			)
			t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.WithoutCancel(t.Context()))) })
			executor := &Executor{
				tools: map[string]routing.Tool{}, requests: map[string]any{},
				metrics: metrics.NewGroup(metrics.CreateGroupParams{}).MCP,
				tracer:  provider.Tracer("test"),
			}
			service := NewMockPostmortemService(gomock.NewController(t))
			payload := `{}`
			switch name {
			case config.AssistantToolNamePostmortemGet:
				service.EXPECT().Get(gomock.Any(), "incident").Return(postmortemmodel.Postmortem{
					ID: "incident", Markdown: sensitive,
				}, nil)
				executor.registerTools(NewPostmortemGet(service))
				payload = `{"id":"incident"}`
			case config.AssistantToolNamePostmortemSearch:
				service.EXPECT().Search(gomock.Any(), gomock.Any()).Return([]postmortemmodel.Summary{
					{ID: "incident", Summary: sensitive},
				}, nil)
				executor.registerTools(NewPostmortemSearch(service))
			case config.AssistantToolNamePostmortemGenerate:
				service.EXPECT().Generate(gomock.Any(), "incident-chat").Return(postmortem.GenerationResult{
					Artifact: conversation.Artifact{Summary: sensitive}, Answer: "Postmortem created.",
				}, nil)
				executor.registerTools(NewPostmortemGenerate(service))
			case config.AssistantToolNameArtifactSearch:
				db := testutil.OpenSQLite(t)
				history := conversation.NewSQLHistoryStorage(db)
				_, err := history.SaveTurns(t.Context(), "incident-chat", conversation.SaveOptions{}, conversation.TokenUsage{},
					conversation.Turn{Role: "assistant", Content: "Created", Artifacts: []conversation.Artifact{{
						Type: conversation.ArtifactTypePullRequest, Label: "PR #1", Summary: sensitive,
						URL: "https://example.com/pull/1",
					}}},
				)
				require.NoError(t, err)
				executor.registerTools(NewArtifactSearch(artifact.NewSQLRepository(db)))
			}
			ctx := routing.WithExecutionContext(t.Context(), routing.ExecutionContext{ConversationID: "incident-chat"})
			result, err := executor.Execute(ctx, routing.Request{ToolName: string(name), Payload: payload})
			require.NoError(t, err)
			assert.Contains(t, result, sensitive, "the assistant must still receive the complete tool result")
			spans := recorder.Ended()
			require.Len(t, spans, 1)
			assert.Equal(t, codes.Ok, spans[0].Status().Code)
			attrs := make(map[attribute.Key]attribute.Value)
			for _, attr := range spans[0].Attributes() {
				attrs[attr.Key] = attr.Value
				assert.NotContains(t, attr.Value.Emit(), sensitive)
			}
			assert.NotContains(t, attrs, tracing.GenAIToolCallResult)
			assert.Equal(t, int64(len(result)), attrs[tracing.AssistantToolResultChars].AsInt64())
		})
	}
}
