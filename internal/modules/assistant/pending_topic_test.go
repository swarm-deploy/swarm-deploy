package assistant

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"go.uber.org/mock/gomock"
)

func TestAssistantPendingTopicChangeReachesReadAndCancelsMutation(t *testing.T) {
	for _, stage := range []PendingOperationStage{PendingOperationCollecting, PendingOperationConfirmation} {
		for _, message := range []string{
			"Сколько сейчас открытых алертов?", "Есть ли ошибки в кластере?",
			"Какие сейчас открытые алерты?", "Are there any open alerts?",
			"Дай сводку инцидентов за сегодня", "Summarize current incidents",
		} {
			t.Run(string(stage)+"/"+message, func(t *testing.T) {
				tools := NewMockToolExecutor(gomock.NewController(t))
				tools.EXPECT().Definitions().Return(assistantTestToolDefinitions()).AnyTimes()
				tools.EXPECT().Execute(gomock.Any(), routing.Request{ToolName: "alert_list", ToolCallID: "load-alert_list", Payload: `{"status":"open"}`}).Return(`{"alerts":[]}`, nil)
				requests := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					requests++
					switch requests {
					case 1:
						writeChatResponse(t, w, `{"names":["alert_list"]}`, nil)
					case 2:
						writeChatResponse(t, w, "", testToolCalls("alert_list", `{"status":"open"}`))
					default:
						writeChatResponse(t, w, "No open alerts.", nil)
					}
				}))
				defer server.Close()
				svc := newAssistantTestService(t, server.URL, serviceStore(t, nil), tools, nil)
				svc.conversationStorage.Append("topic", false, conversation.Turn{Role: "user", Content: "Измени реплики prod/api"})
				op := PendingOperation{Type: OperationServiceReplicasSet, Stage: stage, Target: "prod/api", Stack: "prod", Service: "api"}
				if stage == PendingOperationConfirmation {
					replicas := uint64(3)
					op.Replicas = &replicas
				}
				svc.graph.operations.pending.set("topic", op)
				response := svc.Chat(t.Context(), ChatRequest{ConversationID: "topic", Message: message})
				require.Equal(t, StatusCompleted, response.Status, response.ErrorMessage)
				assert.Equal(t, "No open alerts.", response.Answer)
				assert.Nil(t, response.Selection)
				_, pending := svc.graph.operations.pending.get("topic")
				assert.False(t, pending)
				response = svc.Chat(t.Context(), ChatRequest{ConversationID: "topic", Message: "да"})
				require.Equal(t, StatusCompleted, response.Status, response.ErrorMessage)
				assert.Equal(t, 4, requests, "later yes must reach ordinary generation, never the mutation executor")
			})
		}
	}
}

func TestPendingCollectionAcceptsNaturalTargetClarifications(t *testing.T) {
	for _, tc := range []struct{ message, stack string }{
		{"В стеке testenv-whoami.", "testenv-whoami"},
		{"Тот, который в testenv-other.", "testenv-other"},
		{"The one in the other stack, please.", "testenv-other"},
	} {
		t.Run(tc.message, func(t *testing.T) {
			controller := gomock.NewController(t)
			completer := llm.NewMockCompleter(controller)
			completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(llm.CompletionResponse{
				Content: `{"status":"exact","candidate":"` + tc.stack + `/whoami"}`,
			}, nil)
			tools := NewMockToolExecutor(controller)
			flow := newOperationFlow(Config{Localizer: testAssistantTexts(t, "en")}, completer,
				serviceStore(t, []servicedomain.Info{{Stack: "testenv-whoami", Name: "whoami"}, {Stack: "testenv-other", Name: "whoami"}}), tools, guard.NewInjectionChecker(), nil)
			flow.pending.set("target", PendingOperation{Type: OperationServiceRestart, Stage: PendingOperationCollecting, Target: "whoami"})
			turn := flow.beginTurn("target")
			handled, _, _, err := turn.handlePendingOperation(t.Context(), tc.message)
			require.NoError(t, err)
			require.True(t, handled)
			require.NotNil(t, turn.next)
			assert.Equal(t, PendingOperationConfirmation, turn.next.Stage)
			assert.Equal(t, tc.stack, turn.next.Stack)
			assert.NotNil(t, turn.selection)
		})
	}
}
