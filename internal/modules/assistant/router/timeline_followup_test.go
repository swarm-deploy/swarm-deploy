package router

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"go.uber.org/mock/gomock"
)

func TestRouterTimelineFollowupIsReadOnly(t *testing.T) {
	for _, message := range []string{"да, покажи таймлайн", "да покажи таймлайн", "yes, show the timeline"} {
		t.Run(message, func(t *testing.T) {
			chat := llm.NewMockCompleter(gomock.NewController(t))
			chat.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request llm.CompletionRequest) (llm.CompletionResponse, error) {
				require.Len(t, request.Messages, 4)
				prompt := request.Messages[0].Content
				assert.Contains(t, prompt, "Read-only inspection, including timeline follow-ups, requires operation=null")
				assert.Contains(t, prompt, "history/offers or route=deployments do not authorize sync")
				assert.Contains(t, prompt, `Assistant offers a deployment timeline; user "да, покажи таймлайн" -> deployments; deployment_history; operation=null`)
				assert.Equal(t, "Расскажи как прошел деплой ntfy", request.Messages[1].Content)
				assert.Contains(t, request.Messages[2].Content, "deploy_timeline_get")
				assert.Equal(t, message, request.Messages[3].Content)
				operation := requireSchemaMap(t, requireSchemaProperty(t,
					requireSchemaProperties(t, requireSchemaMap(t, request.StructuredOutput.Schema)["properties"]), "operation"))
				assert.Contains(t, operation["description"], "Null for read-only inspection")
				return llm.CompletionResponse{Content: `{"route":"deployments","capabilities":["deployment_history"],"operation":null,"scoped_request":"покажи таймлайн деплоя ntfy"}`}, nil
			}).Times(1)
			result, err := New(chat, "test-model", time.UTC).Route(t.Context(), Request{Message: message,
				RecentHistory: []conversation.Turn{
					{Role: "user", Content: "Расскажи как прошел деплой ntfy"},
					{Role: "assistant", Content: "Деплой ntfy завершился успешно. Хочешь, покажу детальную историю этого деплоя (deploy_timeline_get)?"},
				},
			})
			require.NoError(t, err)
			assert.Equal(t, RouteDeployments, result.Route)
			assert.Equal(t, []Capability{CapabilityDeploymentHistory}, result.Capabilities)
			assert.Nil(t, result.Operation)
			assert.Equal(t, "покажи таймлайн деплоя ntfy", result.ScopedRequest)
		})
	}
}
