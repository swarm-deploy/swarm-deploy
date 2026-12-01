package tools

import (
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem"
	postmortemmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"go.uber.org/mock/gomock"
)

func TestNewConversationCanSearchAndReadPostmortemWithoutRawChatHistory(t *testing.T) {
	service := NewMockPostmortemService(gomock.NewController(t))
	createdAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	summary := postmortemmodel.Summary{
		ID: "postmortem-1", SourceChatID: "source-chat", Title: "API outage", Summary: "Network failure",
		Resources: []postmortemmodel.Resource{{Stack: "prod", Service: "api"}}, CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	full := postmortemmodel.Postmortem{
		ID: summary.ID, SourceChatID: summary.SourceChatID, Title: summary.Title, Summary: summary.Summary,
		Resources: summary.Resources, Markdown: "# API outage", CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	service.EXPECT().Search(gomock.Any(), postmortemmodel.SearchFilter{Query: "outage", Limit: 5}).
		Return([]postmortemmodel.Summary{summary}, nil)
	service.EXPECT().Get(gomock.Any(), "postmortem-1").Return(full, nil)

	ctx := routing.WithExecutionContext(t.Context(), routing.ExecutionContext{ConversationID: "new-chat"})
	searchResponse, err := NewPostmortemSearch(service).Execute(ctx, routing.Request{Payload: postmortemSearchRequest{
		Query: "outage", Limit: postmortemIntPointer(5),
	}})
	require.NoError(t, err)
	getResponse, err := NewPostmortemGet(service).Execute(ctx, routing.Request{Payload: postmortemGetRequest{ID: "postmortem-1"}})
	require.NoError(t, err)

	encodedSearch, err := json.Marshal(searchResponse.Payload)
	require.NoError(t, err)
	encodedGet, err := json.Marshal(getResponse.Payload)
	require.NoError(t, err)
	assert.NotContains(t, string(encodedSearch), "secret source chat phrase")
	assert.NotContains(t, string(encodedGet), "secret source chat phrase")
	assert.NotContains(t, string(encodedSearch), "messages")
	assert.NotContains(t, string(encodedGet), "messages")
	assert.Contains(t, string(encodedGet), "# API outage")
}

func TestPostmortemGenerateUsesTrustedCurrentConversation(t *testing.T) {
	service := NewMockPostmortemService(gomock.NewController(t))
	createdAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	artifact := conversation.Artifact{
		Type: conversation.ArtifactTypePostmortem, Label: "API outage", PostmortemID: "postmortem-1",
		Title: "API outage", Summary: "summary", SourceChatID: "trusted-chat", CreatedAt: &createdAt,
	}
	service.EXPECT().Generate(gomock.Any(), "trusted-chat").Return(postmortem.GenerationResult{
		Postmortem: postmortemmodel.Postmortem{ID: "postmortem-1"}, Artifact: artifact,
		Answer: "Postmortem created.", AnswerSequence: 4,
	}, nil)
	ctx := routing.WithExecutionContext(t.Context(), routing.ExecutionContext{ConversationID: "trusted-chat"})

	response, err := NewPostmortemGenerate(service).Execute(ctx, routing.Request{Payload: map[string]any{
		"conversation_id": "model-selected-chat",
	}})
	require.NoError(t, err)
	result, ok := response.Payload.(postmortem.GenerationResult)
	require.True(t, ok)
	assert.Equal(t, "trusted-chat", result.Artifact.SourceChatID)
	encoded, err := json.Marshal(response.Payload)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "postmortem\":")
}

func postmortemIntPointer(value int) *int { return &value }
