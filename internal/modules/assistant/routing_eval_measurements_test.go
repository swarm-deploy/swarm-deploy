package assistant

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/router"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	toolrouting "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
)

type routingEvalTool struct {
	Type     string                  `json:"type"`
	Function routingEvalToolFunction `json:"function"`
}

type routingEvalToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type routingEvalCatalogEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func TestRoutingEvalMeasurements(t *testing.T) {
	executor := tools.NewExecutor(
		&resources.Module{}, nil, &gitops.Module{}, &usecase.ServiceSelfHealChanger{},
		&usecase.ServiceImagePinner{}, (*deploymentstore.Store)(nil), &alertmanagement.Module{},
		&event.Module{}, &swarm.Swarm{}, nil, nil, nil, nil, nil, nil, config.Spec{},
	)
	executor.RegisterArtifactTools(nil)
	executor.RegisterPostmortemTools(nil)

	definitions := executor.Definitions()
	readOnlyDefinitions := filterReadOnlyDefinitions(definitions)
	diagnosticsDefinitions := filterDefinitionsByName(
		readOnlyDefinitions,
		capabilityToolSet(nil, routerDefaultDiagnosticsCapabilities()),
	)
	serviceDiagnosticsDefinitions := filterDefinitionsByName(
		readOnlyDefinitions,
		capabilityToolSet(nil, routerServiceDiagnosticsCapabilities()),
	)
	variantBBaseNames := routingEvalVariantBBaseNames()
	variantBBaseDefinitions := filterDefinitionsByName(definitions, variantBBaseNames)
	variantBBaseDefinitions = append(variantBBaseDefinitions, routingEvalToolsLoadDefinition())
	variantBCatalogDefinitions := filterDefinitionsExcludingNames(definitions, variantBBaseNames)

	reportRoutingEvalSize(t, "main_system_prompt_platform", buildSystemPrompt("", platformPrompt, "Reply in Russian.", maxToolIterations))
	reportRoutingEvalSize(t, "main_system_prompt_services", buildSystemPrompt("", servicesPrompt, "Reply in Russian.", maxToolIterations))
	reportRoutingEvalSize(t, "main_system_prompt_diagnostics", buildSystemPrompt("", diagnosticsPrompt, "Reply in Russian.", maxToolIterations))
	reportRoutingEvalSize(t, "main_system_prompt_deployments", buildSystemPrompt("", deploymentsPrompt, "Reply in Russian.", maxToolIterations))
	reportRoutingEvalSize(t, "experimental_system_prompt", buildSystemPrompt("", routingEvalPrompt, "Reply in Russian.", routingEvalMaxToolIterations))
	reportRoutingEvalTools(t, "registered_all", definitions)
	reportRoutingEvalCatalog(t, "registered_catalog", definitions)
	reportRoutingEvalTools(t, "model_read_only_all", readOnlyDefinitions)
	reportRoutingEvalTools(t, "diagnostics_default", diagnosticsDefinitions)
	reportRoutingEvalTools(t, "diagnostics_service", serviceDiagnosticsDefinitions)
	reportRoutingEvalCatalog(t, "model_read_only_catalog", readOnlyDefinitions)
	reportRoutingEvalTools(t, "variant_b_base_tools", variantBBaseDefinitions)
	reportRoutingEvalCatalogText(t, "variant_b_catalog_remaining", variantBCatalogDefinitions)
}

func routerDefaultDiagnosticsCapabilities() []router.Capability {
	return router.DefaultCapabilities(router.RouteDiagnostics)
}

func routerServiceDiagnosticsCapabilities() []router.Capability {
	return []router.Capability{router.CapabilityServiceContext, router.CapabilityServiceRuntime}
}

func filterReadOnlyDefinitions(definitions []toolrouting.ToolDefinition) []toolrouting.ToolDefinition {
	filtered := make([]toolrouting.ToolDefinition, 0, len(definitions))
	for _, definition := range definitions {
		if !definition.Writable {
			filtered = append(filtered, definition)
		}
	}
	return filtered
}

func filterDefinitionsByName(
	definitions []toolrouting.ToolDefinition,
	names map[string]struct{},
) []toolrouting.ToolDefinition {
	filtered := make([]toolrouting.ToolDefinition, 0, len(definitions))
	for _, definition := range definitions {
		if _, ok := names[string(definition.Name)]; ok {
			filtered = append(filtered, definition)
		}
	}
	return filtered
}

func filterDefinitionsExcludingNames(
	definitions []toolrouting.ToolDefinition,
	names map[string]struct{},
) []toolrouting.ToolDefinition {
	filtered := make([]toolrouting.ToolDefinition, 0, len(definitions))
	for _, definition := range definitions {
		if _, ok := names[string(definition.Name)]; !ok {
			filtered = append(filtered, definition)
		}
	}
	return filtered
}

func routingEvalVariantBBaseNames() map[string]struct{} {
	names := make(map[string]struct{}, len(routingEvalBaseToolNames))
	for _, name := range routingEvalBaseToolNames {
		names[name] = struct{}{}
	}
	return names
}

func reportRoutingEvalTools(t *testing.T, name string, definitions []toolrouting.ToolDefinition) {
	t.Helper()
	wire := make([]routingEvalTool, 0, len(definitions))
	for _, definition := range definitions {
		wire = append(wire, routingEvalTool{
			Type: "function",
			Function: routingEvalToolFunction{
				Name: string(definition.Name), Description: definition.Description,
				Parameters: definition.ParametersJSONSchema,
			},
		})
	}
	reportRoutingEvalJSON(t, name, wire, len(definitions))
}

func reportRoutingEvalCatalog(t *testing.T, name string, definitions []toolrouting.ToolDefinition) {
	t.Helper()
	catalog := make([]routingEvalCatalogEntry, 0, len(definitions))
	for _, definition := range definitions {
		catalog = append(catalog, routingEvalCatalogEntry{
			Name: string(definition.Name), Description: definition.Description,
		})
	}
	reportRoutingEvalJSON(t, name, catalog, len(definitions))
}

func reportRoutingEvalCatalogText(t *testing.T, name string, definitions []toolrouting.ToolDefinition) {
	t.Helper()
	var catalog strings.Builder
	for index, definition := range definitions {
		if index > 0 {
			catalog.WriteByte('\n')
		}
		catalog.WriteString(string(definition.Name))
		catalog.WriteString(": ")
		catalog.WriteString(strings.TrimSpace(definition.Description))
	}
	reportRoutingEvalSize(t, name, catalog.String())
	fmt.Printf("ROUTING_EVAL %s count=%d\n", name, len(definitions))
}

func reportRoutingEvalJSON(t *testing.T, name string, value any, count int) {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %s: %v", name, err)
	}
	fmt.Printf("ROUTING_EVAL %s count=%d bytes=%d chars=%d\n", name, count, len(encoded), utf8.RuneCount(encoded))
}

func reportRoutingEvalSize(t *testing.T, name, value string) {
	t.Helper()
	fmt.Printf("ROUTING_EVAL %s bytes=%d chars=%d\n", name, len(value), utf8.RuneCountInString(value))
}
