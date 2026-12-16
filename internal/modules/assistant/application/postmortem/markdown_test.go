package postmortem

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/markdown"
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

	for _, locale := range []string{"en", "ru"} {
		t.Run(locale, func(t *testing.T) {
			localizer, err := texts.New(locale)
			require.NoError(t, err)
			renderer, err := NewMarkdownRenderer(localizer.Text)
			require.NoError(t, err)
			got, err := renderer.Render(generated)
			require.NoError(t, err)
			want, err := os.ReadFile("testdata/postmortem." + locale + ".golden")
			require.NoError(t, err)
			assert.Equal(t, string(want), got)
		})
	}
}

func TestMarkdownRendererShowsUnknownStructuredValues(t *testing.T) {
	markdown, err := newTestMarkdownRenderer(t).Render(Generated{Title: "Incident"})
	require.NoError(t, err)

	assert.Contains(t, markdown, "## Summary\n\n_Not established._")
	assert.Contains(t, markdown, "- **Alert IDs:** _Not established._")
	assert.Contains(t, markdown, "- **Started:** _Not established._")
}

func newTestMarkdownRenderer(t *testing.T) *markdown.Renderer {
	t.Helper()
	localizer, err := texts.New("en")
	require.NoError(t, err)
	renderer, err := NewMarkdownRenderer(localizer.Text)
	require.NoError(t, err)
	return renderer
}
