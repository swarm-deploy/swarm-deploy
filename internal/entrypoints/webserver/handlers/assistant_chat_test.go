package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
)

type capturingAssistant struct {
	*assistant.DisabledAssistant
	request assistant.ChatRequest
}

func (a *capturingAssistant) Chat(_ context.Context, request assistant.ChatRequest) assistant.ChatResponse {
	a.request = request
	return assistant.ChatResponse{Status: assistant.StatusCompleted}
}

func TestAssistantChatMapsIncidentInvestigationFlag(t *testing.T) {
	localizer := newTestAssistantTexts(t, "en")
	service := &capturingAssistant{DisabledAssistant: assistant.NewDisabledAssistant(localizer)}
	h := &handler{assistant: service, assistantTexts: localizer}

	_, err := h.AssistantChat(context.Background(), &generated.AssistantChatRequest{
		Message:               generated.NewOptString("Create a postmortem"),
		IncidentInvestigation: generated.NewOptBool(true),
	})

	require.NoError(t, err)
	assert.True(t, service.request.IncidentInvestigation)
}

func TestAssistantChatRejectsOversizedRequest(t *testing.T) {
	localizer := newTestAssistantTexts(t, "en")
	h := &handler{assistant: assistant.NewDisabledAssistant(localizer), assistantTexts: localizer}

	response, err := h.AssistantChat(context.Background(), &generated.AssistantChatRequest{
		Message: generated.NewOptString(strings.Repeat("x", assistantChatRequestMaxBytes)),
		Title:   generated.NewOptString("Title"),
	})

	require.Error(t, err)
	assert.Nil(t, response)
	var statusErr *statusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusRequestEntityTooLarge, statusErr.code)
	assert.Contains(t, err.Error(), "too large")
}

func TestAssistantChatAcceptsRequestAtLimit(t *testing.T) {
	localizer := newTestAssistantTexts(t, "en")
	h := &handler{assistant: assistant.NewDisabledAssistant(localizer), assistantTexts: localizer}

	response, err := h.AssistantChat(context.Background(), &generated.AssistantChatRequest{
		Message:  generated.NewOptString(strings.Repeat("x", assistantChatRequestMaxBytes)),
		ReadOnly: generated.NewOptBool(true),
	})

	require.NoError(t, err)
	require.NotNil(t, response)
	assert.Equal(t, generated.AssistantChatResponseStatusDisabled, response.Status)
	assert.False(t, response.ReadOnly.IsSet())
}

func TestGeneratedAssistantChatResponseIncludesSelection(t *testing.T) {
	response := toGeneratedAssistantChatResponse(assistant.ChatResponse{
		Status:      assistant.StatusCompleted,
		Outcome:     assistant.ChatOutcomeOperationBlocked,
		Restriction: assistant.ChatRestrictionReadOnly,
		Operation:   "deploy_sync_trigger",
		Selection: &assistant.Selection{Options: []assistant.SelectionOption{{
			Label: "api", Description: "core", Value: "core/api",
		}}},
		Artifacts: []assistant.Artifact{{
			Type: conversation.ArtifactTypePullRequest, Label: "PR #42", URL: "https://example.com/pull/42",
		}},
	})

	selection, ok := response.Selection.Get()
	require.True(t, ok)
	require.Len(t, selection.Options, 1)
	assert.Equal(t, "api", selection.Options[0].Label)
	assert.Equal(t, "core", selection.Options[0].Description.Value)
	assert.Equal(t, "core/api", selection.Options[0].Value)
	require.Len(t, response.Artifacts, 1)
	assert.Equal(t, "pull_request", response.Artifacts[0].Type)
	assert.Equal(t, "PR #42", response.Artifacts[0].Label)
	assert.Equal(t, "https://example.com/pull/42", response.Artifacts[0].URL.Value)
	assert.Equal(t, assistant.ChatOutcomeOperationBlocked, response.Outcome.Value)
	assert.Equal(t, assistant.ChatRestrictionReadOnly, response.Restriction.Value)
	assert.Equal(t, "deploy_sync_trigger", response.Operation.Value)
}

func TestGeneratedAssistantPostmortemArtifactIsCompact(t *testing.T) {
	createdAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	artifacts := toGeneratedAssistantArtifacts([]assistant.Artifact{{
		ID: "postmortem-1", Type: conversation.ArtifactTypePostmortem, Label: "API outage",
		Summary: "Requests failed", CreatedAt: &createdAt,
	}})

	require.Len(t, artifacts, 1)
	assert.Equal(t, "postmortem", artifacts[0].Type)
	assert.Equal(t, "postmortem-1", artifacts[0].ID.Value)
	assert.Equal(t, "API outage", artifacts[0].Label)
	assert.Equal(t, "Requests failed", artifacts[0].Summary.Value)
	assert.Equal(t, createdAt, artifacts[0].CreatedAt.Value)
	assert.False(t, artifacts[0].URL.IsSet())
}
