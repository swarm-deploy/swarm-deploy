package engine

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

func TestModelToolsContainOnlyProviderData(t *testing.T) {
	schema := map[string]any{"type": "object"}
	converted := modelTools([]routing.ToolDefinition{{
		Name:                  "service_get",
		Description:           "Returns service data.",
		ParametersJSONSchema:  schema,
		Request:               struct{ Stack string }{Stack: "private"},
		Writable:              true,
		Terminal:              true,
		TerminalOnError:       true,
		IncidentInvestigation: true,
	}})

	assert.Equal(t, []domain.ModelTool{{
		Name: "service_get", Description: "Returns service data.", ParametersJSONSchema: schema,
	}}, converted)
}
