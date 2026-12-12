package assistant

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
)

func TestDisabledAssistantRenameChatReportsMissing(t *testing.T) {
	localizer, err := texts.New("en")
	require.NoError(t, err)

	title, found, err := NewDisabledAssistant(localizer).RenameChat(t.Context(), "chat", "Title")
	require.NoError(t, err)
	assert.Empty(t, title)
	assert.False(t, found)
}
