package postmortem

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
)

func TestMarkdownRendererRendersLocalizedStructuredContent(t *testing.T) {
	startedAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	endedAt := startedAt.Add(time.Hour)
	dueAt := startedAt.Add(24 * time.Hour)
	generated := Generated{
		Title: "API outage", Summary: "Requests failed", Impact: "API was unavailable",
		Resources: []domain.Resource{{Stack: "prod", Service: "api"}},
		Timeline: []domain.TimelineEntry{{
			At: &startedAt, Description: "Alert opened", Assumption: true,
		}},
		RootCause: "Network failure", Resolution: "Route restored",
		CorrectiveActions: []domain.CorrectiveAction{{
			Description: "Add probe", Status: domain.CorrectiveActionStatusPlanned,
			Owner: "platform", DueAt: &dueAt,
		}},
		References: domain.PostmortemReferences{
			AlertIDs: []string{"alert-1"}, DeploymentIDs: []string{"deployment-1"},
		},
		IncidentStartedAt: &startedAt, IncidentEndedAt: &endedAt,
	}

	tests := []struct {
		name     string
		locale   string
		contains []string
	}{
		{
			name: "English", locale: "en",
			contains: []string{
				"# API outage", "## Affected resources", "`prod/api`", "_(assumption)_",
				"**Status:** planned", "`alert-1`", "## Incident period",
			},
		},
		{
			name: "Russian", locale: "ru",
			contains: []string{
				"# API outage", "## Затронутые ресурсы", "`prod/api`", "_(предположение)_",
				"**Статус:** запланировано", "`deployment-1`", "## Период инцидента",
			},
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			localizer, err := texts.New(testCase.locale)
			require.NoError(t, err)
			markdown := NewMarkdownRenderer(localizer.Text).Render(generated)
			for _, expected := range testCase.contains {
				assert.Contains(t, markdown, expected)
			}
		})
	}
}

func TestMarkdownRendererShowsUnknownStructuredValues(t *testing.T) {
	markdown := newTestMarkdownRenderer(t).Render(Generated{Title: "Incident"})

	assert.Contains(t, markdown, "## Summary\n\n_Not established._")
	assert.Contains(t, markdown, "- **Alert IDs:** _Not established._")
	assert.Contains(t, markdown, "- **Started:** _Not established._")
}

func newTestMarkdownRenderer(t *testing.T) *MarkdownRenderer {
	t.Helper()
	localizer, err := texts.New("en")
	require.NoError(t, err)
	return NewMarkdownRenderer(localizer.Text)
}
