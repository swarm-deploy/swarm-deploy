package assistant

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	assistantmodule "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
)

func TestAssistantChatRejectsOversizedRequest(t *testing.T) {
	localizer := newTestAssistantTexts(t, "en")
	h := New(assistantmodule.NewDisabledAssistant(localizer), localizer, weblinks.Router{}, nil, nil)

	response, err := h.AssistantChat(context.Background(), &generated.AssistantChatRequest{
		Message: generated.NewOptString(strings.Repeat("x", assistantChatRequestMaxBytes)),
		Title:   generated.NewOptString("Title"),
	})

	require.Error(t, err)
	assert.Nil(t, response)
	var statusErr *httpresponse.StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusRequestEntityTooLarge, statusErr.StatusCode())
	assert.Contains(t, err.Error(), "too large")
}

func TestAssistantChatAcceptsRequestAtLimit(t *testing.T) {
	localizer := newTestAssistantTexts(t, "en")
	h := New(assistantmodule.NewDisabledAssistant(localizer), localizer, weblinks.Router{}, nil, nil)

	response, err := h.AssistantChat(context.Background(), &generated.AssistantChatRequest{
		Message:  generated.NewOptString(strings.Repeat("x", assistantChatRequestMaxBytes)),
		ReadOnly: generated.NewOptBool(true),
	})

	require.NoError(t, err)
	chatResponse, ok := response.(*generated.AssistantChatResponse)
	require.True(t, ok)
	assert.Equal(t, generated.AssistantChatResponseStatusDisabled, chatResponse.Status)
	assert.False(t, chatResponse.ReadOnly.IsSet())
}

func TestGeneratedAssistantChatResponseIncludesSelection(t *testing.T) {
	h := New(nil, newTestAssistantTexts(t, "ru"), weblinks.NewRouter("https://swarm.example", "/swarm"), nil, nil)
	response := h.toGeneratedAssistantChatResponse(assistantdomain.ChatResponse{
		Navigation:  []assistantdomain.Navigation{{Type: "cron_history", Service: "backup", Stack: "prod", RunID: "run-42"}},
		Status:      assistantdomain.StatusCompleted,
		Outcome:     assistantdomain.ChatOutcomeOperationBlocked,
		Restriction: assistantdomain.ChatRestrictionReadOnly,
		Operation:   "deploy_sync_trigger",
		Selection: &assistantdomain.Selection{Options: []assistantdomain.SelectionOption{{
			Label: "api", Description: "core", Value: "core/api",
		}}},
		Artifacts: []assistantdomain.Artifact{{
			Type: assistantdomain.ArtifactTypePullRequest, Label: "PR #42", URL: "https://example.com/pull/42",
		}},
	})

	require.Len(t, response.Navigation, 1)
	assert.Equal(t, "История запусков", response.Navigation[0].Label)
	assert.Equal(t, "https://swarm.example/swarm/realtime?cronHistory=1&cronRun=run-42&service=backup&stack=prod",
		response.Navigation[0].URL)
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
	assert.Equal(t, assistantdomain.ChatOutcomeOperationBlocked, response.Outcome.Value)
	assert.Equal(t, assistantdomain.ChatRestrictionReadOnly, response.Restriction.Value)
	assert.Equal(t, "deploy_sync_trigger", response.Operation.Value)
}

func TestGeneratedAssistantPostmortemArtifactIsCompact(t *testing.T) {
	createdAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	artifacts := toGeneratedAssistantArtifacts([]assistantdomain.Artifact{{
		ID: "postmortem-1", Type: assistantdomain.ArtifactTypePostmortem, Label: "API outage",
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
