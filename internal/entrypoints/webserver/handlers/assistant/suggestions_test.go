package assistant

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
)

const suggestionAlertID = "550e8400-e29b-41d4-a716-446655440000"

func TestAlertSuggestionQuestionTemplates(t *testing.T) {
	createdAt := time.Date(2026, time.October, 21, 12, 0, 0, 0, time.UTC)
	testCases := []struct {
		name         string
		kind         alertdomain.AlertKind
		resourceType alertdomain.ResourceType
		resourceID   string
		want         string
	}{
		{name: "deployment", kind: alertdomain.AlertKindSyncFailed, resourceType: alertdomain.ResourceTypeStack,
			resourceID: "payments", want: "Why did the deployment of payments fail?"},
		{name: "git", kind: alertdomain.AlertKindGitRepositoryUnavailable,
			resourceType: alertdomain.ResourceTypeRepository, resourceID: "origin", want: "Why is Git connectivity unavailable?"},
		{name: "node", kind: alertdomain.AlertKindNodeDisconnected, resourceType: alertdomain.ResourceTypeNode,
			resourceID: "worker-2", want: "Why is node worker-2 unavailable?"},
		{name: "unknown", kind: alertdomain.AlertKind("future_kind"), resourceType: alertdomain.ResourceType("service"),
			resourceID: "nginx", want: "What caused the alert for service nginx?"},
		{name: "unknown without resource", kind: alertdomain.AlertKind("future_kind"), want: "What caused this alert?"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			suggestion, ok := assistantAlertSuggestion(newTestAssistantTexts(t, "en"), alertdomain.Alert{
				ID: suggestionAlertID, Kind: testCase.kind, ResourceType: testCase.resourceType,
				ResourceID: testCase.resourceID, OpenedAt: createdAt,
			})
			require.True(t, ok)
			assert.Equal(t, testCase.want, suggestion.Title)
			assert.NotContains(t, suggestion.Prompt, suggestionAlertID)
		})
	}
}

func newTestAssistantTexts(t *testing.T, locale string) *texts.Localizer {
	t.Helper()
	localizer, err := texts.New(locale)
	require.NoError(t, err)
	return localizer
}
