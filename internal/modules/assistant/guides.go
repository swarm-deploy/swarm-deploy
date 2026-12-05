package assistant

import (
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

const assistantGuideLoadTool = "assistant_guide_load"

var assistantGuideTopics = []string{
	"diagnostics",
	"services",
	"deployments",
	"cluster",
	"lookups",
	"platform",
}

type guideLoadRequest struct {
	// Topics identifies the domain playbooks to load.
	Topics []string `json:"topics"`
}

type guideLoadItem struct {
	// Topic is the requested domain playbook identifier.
	Topic string `json:"topic"`
	// Content is the operational guidance for the topic.
	Content string `json:"content"`
}

type guideLoadResponse struct {
	// Guides contains the requested domain playbooks in order.
	Guides []guideLoadItem `json:"guides"`
}

func assistantGuideLoadDefinition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name: config.AssistantToolName(assistantGuideLoadTool),
		Description: "Load domain operational playbooks before interpreting specialized diagnostics, " +
			"deployments/releases, service image checks, cluster incidents, TLS/DNS lookups, " +
			"or swarm-deploy installation/feedback guidance. Read-only; can run alongside lookup tools.",
		ParametersJSONSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"topics"},
			"properties": map[string]any{
				"topics": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "string",
						"enum": assistantGuideTopics,
					},
					"minItems":    1,
					"description": "One or more domain playbook topics to load.",
				},
			},
		},
	}
}

func executeGuideLoad(call llm.ToolCall) (string, error) {
	var request guideLoadRequest
	if err := json.Unmarshal([]byte(strings.TrimSpace(call.Arguments)), &request); err != nil {
		return "", fmt.Errorf("decode %s arguments: %w", assistantGuideLoadTool, err)
	}
	if len(request.Topics) == 0 {
		return "", fmt.Errorf("%s requires at least one topic", assistantGuideLoadTool)
	}

	seen := make(map[string]struct{}, len(request.Topics))
	guides := make([]guideLoadItem, 0, len(request.Topics))
	for _, rawTopic := range request.Topics {
		topic := strings.ToLower(strings.TrimSpace(rawTopic))
		if _, dup := seen[topic]; dup {
			continue
		}
		content, ok := domainGuideContent(topic)
		if !ok {
			return "", fmt.Errorf(
				"unknown guide topic %q; valid topics: %s",
				rawTopic,
				strings.Join(assistantGuideTopics, ", "),
			)
		}
		seen[topic] = struct{}{}
		guides = append(guides, guideLoadItem{Topic: topic, Content: content})
	}

	encoded, err := json.Marshal(guideLoadResponse{Guides: guides})
	if err != nil {
		return "", fmt.Errorf("encode %s result: %w", assistantGuideLoadTool, err)
	}
	return string(encoded), nil
}

func domainGuideContent(topic string) (string, bool) {
	switch topic {
	case "diagnostics":
		return strings.TrimSpace(diagnosticsPrompt), true
	case "services":
		return strings.TrimSpace(servicesPrompt), true
	case "deployments":
		return strings.TrimSpace(deploymentsPrompt), true
	case "cluster":
		return strings.TrimSpace(clusterPrompt), true
	case "lookups":
		return strings.TrimSpace(lookupsPrompt), true
	case "platform":
		return strings.TrimSpace(platformPrompt), true
	default:
		return "", false
	}
}
