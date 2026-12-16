package chat

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	builtintools "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"go.uber.org/mock/gomock"
)

func TestTimelineFollowupUsesKnownDeploymentWithoutSyncConfirmation(t *testing.T) {
	for _, message := range []string{"да, покажи таймлайн", "да покажи таймлайн", "yes, show the timeline"} {
		t.Run(message, func(t *testing.T) {
			tools := routing.NewMockExecutor(gomock.NewController(t))
			tools.EXPECT().Definitions().Return([]routing.ToolDefinition{
				builtintools.NewDeploymentTimelineGet(nil).Definition(),
				{Name: config.AssistantToolNameDeploySyncTrigger, Writable: true, Terminal: true},
			}).AnyTimes()
			timeline := `{"deployment":{"id":"ntfy-deploy-42","stack":"ntfy"},"events":[{"kind":"commit_created"},{"kind":"attempt_succeeded"}],"completeness":{"commit_resolved":true,"journal_available":false}}`
			tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "deploy_timeline_get", ToolCallID: "timeline", Payload: `{"deployment_id":"ntfy-deploy-42"}`}).Return(timeline, nil).Times(1)
			history := newSQLHistory(t)
			_, err := history.SaveTurns(t.Context(), "timeline-chat", domain.SaveOptions{}, domain.TokenUsage{},
				domain.Turn{Role: "user", Content: "Расскажи как прошел деплой ntfy"},
				domain.Turn{Role: "assistant", Content: "Деплой ntfy завершился успешно. Хочешь, покажу детальную историю этого деплоя (deploy_timeline_get)?",
					ToolCalls: []domain.ToolCall{{Name: "deployment_get", Arguments: `{"id":"ntfy-deploy-42"}`, Result: `{"deployment":{"id":"ntfy-deploy-42","stack":"ntfy","status":"succeeded"}}`}}},
			)
			require.NoError(t, err)
			var requests []capturedChatRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				request := decodeCapturedChatRequest(t, req)
				requests = append(requests, request)
				w.Header().Set("Content-Type", "application/json")
				switch len(requests) {
				case 1:
					assert.True(t, requestContains(request, "Расскажи как прошел деплой ntfy"))
					assert.True(t, requestContains(request, "Хочешь, покажу"))
					assert.True(t, requestContains(request, "ntfy-deploy-42"), "previous turn must retain deployment identity")
					assert.NotContains(t, capturedToolNames(request), "deploy_sync_trigger")
					writeChatResponse(t, w, "", []map[string]any{modelToolCall("load-tl", engine.ToolLoadToolName, `{"names":["deploy_timeline_get"]}`)})
				case 2:
					assert.Contains(t, capturedToolNames(request), "deploy_timeline_get")
					writeChatResponse(t, w, "", []map[string]any{{"id": "timeline", "type": "function",
						"function": map[string]any{"name": "deploy_timeline_get", "arguments": `{"deployment_id":"ntfy-deploy-42"}`}}})
				case 3:
					assert.True(t, requestContains(request, timeline))
					writeChatResponse(t, w, "Commit created, then the deployment attempt succeeded. Journal evidence is unavailable.", nil)
				case 4:
					writeChatResponse(t, w, "", []map[string]any{modelToolCall("op-sync", engine.OperationPrepareToolName, `{"type":"deploy_sync_trigger"}`)})
				default:
					t.Errorf("unexpected completion request %d", len(requests))
				}
			}))
			defer server.Close()
			service := newRoutingTestServiceWithHistory(t, server.URL, serviceStore(t, nil), tools, nil, history)
			response := service.Chat(t.Context(), domain.ChatRequest{ConversationID: "timeline-chat", Message: message})
			require.Equal(t, domain.StatusCompleted, response.Status)
			assert.Contains(t, response.Answer, "Commit created, then the deployment attempt succeeded. Journal evidence is unavailable.")
			assert.Nil(t, response.Selection)
			assert.Empty(t, response.Operation)
			_, pending := service.operations.Pending(response.ConversationID)
			assert.False(t, pending)
			require.Len(t, requests, 3)
			// An explicit later sync request still enters confirmation and does not execute it.
			syncResponse := service.Chat(t.Context(), domain.ChatRequest{ConversationID: response.ConversationID, Message: "Запусти синхронизацию GitOps"})
			require.Equal(t, domain.StatusCompleted, syncResponse.Status)
			assert.Equal(t, "Start GitOps synchronization?", syncResponse.Answer)
			assert.NotNil(t, syncResponse.Selection)
			_, pending = service.operations.Pending(syncResponse.ConversationID)
			assert.True(t, pending)
			assert.Len(t, requests, 4)
		})
	}
}
