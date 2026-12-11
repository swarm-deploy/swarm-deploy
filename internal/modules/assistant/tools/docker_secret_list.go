package tools

import (
	"context"
	"fmt"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

// DockerSecretList returns current Docker secrets snapshot.
type DockerSecretList struct {
	secrets swarm.SecretManager
}

// NewDockerSecretList creates docker_secret_list component.
func NewDockerSecretList(secretReader swarm.SecretManager) *DockerSecretList {
	return &DockerSecretList{
		secrets: secretReader,
	}
}

// Definition returns tool metadata visible to the model.
func (l *DockerSecretList) Definition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name:        config.AssistantToolNameDockerSecretList,
		Category:    "cluster",
		Description: "Returns current Docker secrets snapshot.",
		ParametersJSONSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Request: struct{}{},
	}
}

// Execute runs docker_secret_list tool.
func (l *DockerSecretList) Execute(ctx context.Context, _ routing.Request) (routing.Response, error) {
	secrets, err := l.secrets.List(ctx, swarm.ListSecretsFilter{})
	if err != nil {
		return routing.Response{}, fmt.Errorf("list secrets: %w", err)
	}

	payload := struct {
		Secrets []swarm.Secret `json:"secrets"`
	}{
		Secrets: secrets,
	}

	return routing.Response{
		Payload: payload,
	}, nil
}
