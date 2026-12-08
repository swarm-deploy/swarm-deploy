package assistant

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	builtintools "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"go.uber.org/mock/gomock"
)

func TestTimelineFollowupUsesKnownDeploymentWithoutSyncConfirmation(t *testing.T) {
	for _, message := range []string{"да, покажи таймлайн", "да покажи таймлайн", "yes, show the timeline"} {
		t.Run(message, func(t *testing.T) {
			tools := NewMockToolExecutor(gomock.NewController(t))
			tools.EXPECT().Definitions().Return([]routing.ToolDefinition{
				builtintools.NewDeploymentTimelineGet(nil).Definition(),
				{Name: config.AssistantToolNameDeploySyncTrigger, Writable: true, Terminal: true},
			}).AnyTimes()
			timeline := `{"deployment":{"id":"ntfy-deploy-42","stack":"ntfy"},"events":[{"kind":"commit_created"},{"kind":"attempt_succeeded"}],"completeness":{"commit_resolved":true,"journal_available":false}}`
			tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "deploy_timeline_get", ToolCallID: "timeline", Payload: `{"deployment_id":"ntfy-deploy-42"}`}).Return(timeline, nil).Times(1)
			history := newSQLHistory(t)
			_, err := history.SaveTurns(t.Context(), "timeline-chat", conversation.SaveOptions{}, conversation.TokenUsage{},
				conversation.Turn{Role: "user", Content: "Расскажи как прошел деплой ntfy"},
				conversation.Turn{Role: "assistant", Content: "Деплой ntfy завершился успешно. Хочешь, покажу детальную историю этого деплоя (deploy_timeline_get)?",
					ToolCalls: []conversation.ToolCall{{Name: "deployment_get", Arguments: `{"id":"ntfy-deploy-42"}`, Result: `{"deployment":{"id":"ntfy-deploy-42","stack":"ntfy","status":"succeeded"}}`}}},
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
					assert.True(t, requestContains(request, "Read-only inspection, including timeline follow-ups, requires operation=null"))
					writeChatResponse(t, w, `{"route":"deployments","capabilities":["deployment_history"],"operation":null,"scoped_request":"покажи таймлайн деплоя ntfy"}`, nil)
				case 2:
					assert.Contains(t, capturedToolNames(request), "deploy_timeline_get")
					assert.NotContains(t, capturedToolNames(request), "deploy_sync_trigger")
					assert.True(t, requestContains(request, "ntfy-deploy-42"), "previous tool evidence must retain deployment identity")
					assert.True(t, requestContains(request, "do not ask to start GitOps synchronization"))
					writeChatResponse(t, w, "", []map[string]any{{"id": "timeline", "type": "function",
						"function": map[string]any{"name": "deploy_timeline_get", "arguments": `{"deployment_id":"ntfy-deploy-42"}`}}})
				case 3:
					assert.True(t, requestContains(request, timeline))
					writeChatResponse(t, w, "Commit created, then the deployment attempt succeeded. Journal evidence is unavailable.", nil)
				case 4:
					writeChatResponse(t, w, `{"route":"deployments","capabilities":["deployment_sync"],"operation":{"type":"deploy_sync_trigger","target":"","replicas":null,"scope":"","expires_at":null},"scoped_request":""}`, nil)
				default:
					t.Errorf("unexpected completion request %d", len(requests))
				}
			}))
			defer server.Close()
			service := newRoutingTestServiceWithHistory(t, server.URL, serviceStore(t, nil), tools, nil, history)
			response := service.Chat(t.Context(), ChatRequest{ConversationID: "timeline-chat", Message: message})
			require.Equal(t, StatusCompleted, response.Status)
			assert.Equal(t, "Commit created, then the deployment attempt succeeded. Journal evidence is unavailable.", response.Answer)
			assert.Nil(t, response.Selection)
			assert.Empty(t, response.Operation)
			_, pending := service.graph.operations.pending.get(response.ConversationID)
			assert.False(t, pending)
			require.Len(t, requests, 3)
			// An explicit later sync request still enters confirmation and does not execute it.
			syncResponse := service.Chat(t.Context(), ChatRequest{ConversationID: response.ConversationID, Message: "Запусти синхронизацию GitOps"})
			require.Equal(t, StatusCompleted, syncResponse.Status)
			assert.Equal(t, "Start GitOps synchronization?", syncResponse.Answer)
			assert.NotNil(t, syncResponse.Selection)
			_, pending = service.graph.operations.pending.get(syncResponse.ConversationID)
			assert.True(t, pending)
			assert.Len(t, requests, 4)
		})
	}
}
