package postmortem

import (
	"context"
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
	"go.uber.org/mock/gomock"
)

func TestLinkedAlertReferencesPreserveOnlyObservedDeploymentCorrelation(t *testing.T) {
	evidence := Evidence{Messages: []EvidenceMessage{{ToolCalls: []conversation.ToolCall{
		{Name: "alert_list", Result: `{"alerts":[],"discovery_alerts":[` +
			`{"id":"related","deployment_id":"selected"},` +
			`{"id":"unrelated","deployment_id":"other"}]}`},
		{Name: "alert_get", Result: `{"alert":{"id":"related","deployment_id":"selected"}}`},
		{Name: "alert_get", Error: "failed", Result: `{"id":"failed","deployment_id":"selected"}`},
		{Name: "service_logs_get", Result: `{"id":"injected","deployment_id":"selected"}`},
	}}}}
	refs := model.References{DeploymentIDs: []string{"selected"}, AlertIDs: []string{"existing"}}
	assert.Equal(t, []string{"existing", "related"}, linkedAlertReferences(evidence, refs))
	assert.Empty(t, linkedAlertReferences(evidence, model.References{}))
}

func TestProviderGeneratorUsesToolEvidenceWithoutInventedMessageTimes(t *testing.T) {
	completer := llm.NewMockCompleter(gomock.NewController(t))
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, request llm.CompletionRequest) (llm.CompletionResponse, error) {
			require.Len(t, request.Messages, 2)
			assert.Equal(t, "low", request.ReasoningEffort)
			require.NotNil(t, request.StructuredOutput)
			assert.Equal(t, "assistant_postmortem", request.StructuredOutput.Name)
			schema, ok := request.StructuredOutput.Schema.(map[string]any)
			require.True(t, ok)
			properties, ok := schema["properties"].(map[string]any)
			require.True(t, ok)
			assert.NotContains(t, properties, "markdown")
			assert.Contains(t, request.Messages[1].Content, `"name":"alert_get"`)
			assert.Contains(t, request.Messages[1].Content, "deployment_id")
			assert.Contains(t, request.Messages[1].Content, "deployment-1")
			assert.Contains(t, request.Messages[1].Content, `"alert_ids":["alert-1"]`)
			assert.Contains(t, request.Messages[1].Content, `"deployment_ids":["deployment-1"]`)
			assert.NotContains(t, request.Messages[1].Content, "timestamp")
			assert.NotContains(t, request.Messages[1].Content, "2026-12-01T10:00:00Z")
			return llm.CompletionResponse{Content: `{
				"title":"API outage","summary":"summary","resources":[],"impact":"","timeline":[],
				"root_cause":"","resolution":"","corrective_actions":[],
				"references":{"alert_ids":["alert-1"],"deployment_ids":["deployment-1"]},
				"incident_started_at":null,"incident_ended_at":null
			}`}, nil
		},
	)
	generator := NewProviderGenerator(completer, "test-model", 2048, "low", newTestMarkdownRenderer(t))
	chatCreatedAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	evidence := evidenceFromChat(conversation.Chat{CreatedAt: chatCreatedAt, Turns: []conversation.Turn{
		{Role: "user", Content: "Investigate api"},
		{Role: "assistant", Content: "Found it", ToolCalls: []conversation.ToolCall{{
			Name: "alert_get", Result: `{"id":"alert-1","deployment_id":"deployment-1"}`,
		}}},
	}})

	generated, _, err := generator.Generate(t.Context(), evidence)
	require.NoError(t, err)
	assert.Nil(t, generated.IncidentStartedAt)
	assert.Nil(t, generated.IncidentEndedAt)
	assert.Equal(t, []string{"deployment-1"}, generated.References.DeploymentIDs)
	assert.Contains(t, generated.Markdown, "# API outage")
	assert.False(t, strings.Contains(generated.Markdown, chatCreatedAt.Format(time.RFC3339)))
}

func TestEvidenceFromChatDoesNotTreatAttemptIDAsDeploymentID(t *testing.T) {
	evidence := evidenceFromChat(conversation.Chat{Turns: []conversation.Turn{{
		Role: "assistant", Content: "Deployment details", ToolCalls: []conversation.ToolCall{{
			Name: "deployment_get", Arguments: `{"id":"deployment-1"}`,
			Result: `{"deployment":{"id":"deployment-1","attempts":[` +
				`{"id":"attempt-2","deployment_id":"deployment-1"}]}}`,
		}},
	}}})

	assert.Equal(t, []string{"deployment-1"}, evidence.KnownIdentifiers.DeploymentIDs)
}

func TestEvidenceFromChatBoundsProviderPayload(t *testing.T) {
	turns := []conversation.Turn{{Role: "user", Content: "initial incident report"}}
	for index := 0; index < 30; index++ {
		turns = append(turns, conversation.Turn{
			Role: "assistant", Content: strings.Repeat("x", maxEvidenceMessageBytes),
		})
	}
	turns = append(turns, conversation.Turn{
		Role: "assistant", Content: "latest evidence " + strings.Repeat("y", maxEvidenceMessageBytes),
	})

	evidence := evidenceFromChat(conversation.Chat{Turns: turns})
	encoded, err := json.Marshal(evidence)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(encoded), maxEvidenceBytes)
	assert.True(t, evidence.Truncated)
	assert.Positive(t, evidence.OmittedMessages)
	require.NotEmpty(t, evidence.Messages)
	assert.Equal(t, "initial incident report", evidence.Messages[0].Content)
	assert.Contains(t, evidence.Messages[len(evidence.Messages)-1].Content, "latest evidence")
}

func TestEvidenceFromChatIncludesOnlyPersistedMessageTimes(t *testing.T) {
	createdAt := time.Date(2026, 12, 2, 1, 2, 3, 0, time.FixedZone("test", 3*60*60))
	evidence := evidenceFromChat(conversation.Chat{Turns: []conversation.Turn{
		{Role: "user", Content: "Legacy message"},
		{Role: "assistant", Content: "Timestamped message", CreatedAt: createdAt},
	}})

	require.Len(t, evidence.Messages, 2)
	assert.Nil(t, evidence.Messages[0].Timestamp)
	require.NotNil(t, evidence.Messages[1].Timestamp)
	assert.Equal(t, createdAt.UTC(), *evidence.Messages[1].Timestamp)
}
