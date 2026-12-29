package handlers

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	secretlabels "github.com/swarm-deploy/cloud-secrets/pkg/secret-labels"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

var dockerSecretNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// CreateSecret creates a standalone Docker Swarm secret.
func (h *handler) CreateSecret(
	ctx context.Context,
	req *generated.CreateSecretRequest,
) (generated.CreateSecretRes, error) {
	if !dockerSecretNamePattern.MatchString(req.Name) {
		return nil, withStatusError(http.StatusBadRequest, "invalid_secret_name",
			"secret name must be 1-64 characters and contain only letters, numbers, dots, dashes, or underscores", nil)
	}
	if req.Value == "" {
		return nil, withStatusError(http.StatusBadRequest, "invalid_secret_value", "secret value is required", nil)
	}

	labels := map[string]string(nil)
	if description, ok := req.Description.Get(); ok && strings.TrimSpace(description) != "" {
		labels = secretlabels.Metadata{Description: strings.TrimSpace(description)}.Labels()
	}
	id, err := h.dockerSecrets.Create(ctx, swarm.CreateSecretRequest{
		Name:   req.Name,
		Data:   []byte(req.Value),
		Labels: labels,
	})
	if err != nil {
		if errors.Is(err, swarm.ErrSecretAlreadyExists) {
			return nil, withStatusError(http.StatusConflict, "secret_already_exists",
				"a Docker secret with this name already exists", err)
		}

		return nil, internalError(err, "unable to create Docker secret")
	}

	return &generated.CreateSecretResponse{ID: id, Name: req.Name}, nil
}
