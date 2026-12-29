package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	secretlabels "github.com/swarm-deploy/cloud-secrets/pkg/secret-labels"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secretmanager"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// ListSecretManagers returns discovered Secret Managers and controller availability.
func (h *handler) ListSecretManagers(ctx context.Context) (*generated.SecretManagersResponse, error) {
	managers, err := h.secretManagers.List(ctx)
	if err != nil {
		return nil, err
	}
	mapped := make([]generated.SecretManagerInfo, 0, len(managers))
	for _, manager := range managers {
		item := generated.SecretManagerInfo{
			Stack:        manager.Stack,
			Service:      manager.Service,
			Kind:         manager.Kind,
			Controllable: manager.Controllable,
			Available:    manager.Available,
			Version:      httpresponse.OptString(manager.Version),
			Error:        httpresponse.OptString(manager.Error),
		}
		if manager.Provider.Name != "" || manager.Provider.Links.Doc != "" || manager.Provider.Links.Manager != "" {
			provider := generated.SecretManagerProvider{Name: manager.Provider.Name}
			if manager.Provider.Links.Doc != "" || manager.Provider.Links.Manager != "" {
				provider.Links = generated.NewOptSecretManagerProviderLinks(generated.SecretManagerProviderLinks{
					Doc:     httpresponse.OptString(manager.Provider.Links.Doc),
					Manager: httpresponse.OptString(manager.Provider.Links.Manager),
				})
			}
			item.Provider = generated.NewOptSecretManagerProvider(provider)
		}
		if manager.LastSyncAt != nil {
			item.LastSyncAt = generated.NewOptDateTime(*manager.LastSyncAt)
		}
		if manager.NextSyncAt != nil {
			item.NextSyncAt = generated.NewOptDateTime(*manager.NextSyncAt)
		}

		mapped = append(mapped, item)
	}

	return &generated.SecretManagersResponse{SecretManagers: mapped}, nil
}

// CreateExternalSecret creates a secret in the selected external provider without synchronizing it.
func (h *handler) CreateExternalSecret(
	ctx context.Context,
	req *generated.CreateExternalSecretRequest,
	params generated.CreateExternalSecretParams,
) (generated.CreateExternalSecretRes, error) {
	key, _ := req.Key.Get()
	description, _ := req.Description.Get()
	result, err := h.secretManagers.Create(ctx, params.Stack, params.Service, secretmanager.CreateRequest{
		Path:        req.Path,
		Key:         key,
		Value:       []byte(req.Value),
		Description: description,
	})
	if err != nil {
		return nil, externalSecretCreateError(err)
	}

	return externalSecretCreateResponse(result), nil
}

func externalSecretCreateResponse(result secretmanager.CreateResult) *generated.CreateExternalSecretResponse {
	response := &generated.CreateExternalSecretResponse{Path: result.Path}
	if result.ManagerURL != "" {
		response.ManagerURL = generated.NewOptString(result.ManagerURL)
	}

	return response
}

func externalSecretCreateError(err error) error {
	switch {
	case errors.Is(err, secretmanager.ErrInvalidCreateRequest),
		errors.Is(err, secretmanager.ErrUnsupportedProvider),
		status.Code(err) == codes.InvalidArgument,
		status.Code(err) == codes.FailedPrecondition:
		return withStatusError(http.StatusBadRequest, "invalid_argument", "invalid external secret request", err)
	case status.Code(err) == codes.AlreadyExists:
		return withStatusError(http.StatusConflict, "secret_already_exists", "secret already exists", err)
	default:
		return secretManagerError(err, withStatusError(http.StatusBadGateway, "secret_manager_error",
			"external secret creation failed", err))
	}
}

// SyncSecretManager triggers a manual Secret Manager synchronization.
func (h *handler) SyncSecretManager(
	ctx context.Context,
	params generated.SyncSecretManagerParams,
) (*generated.SecretManagerSyncResponse, error) {
	result, err := h.secretManagers.Sync(ctx, params.Stack, params.Service)
	if err != nil {
		return nil, secretManagerSyncError(err)
	}

	response := &generated.SecretManagerSyncResponse{
		Created:   int64(result.Created),
		Updated:   int64(result.Updated),
		Removed:   int64(result.Removed),
		Unchanged: int64(result.Unchanged),
	}
	if createdPath, ok := params.CreatedPath.Get(); ok {
		createdKey, _ := params.CreatedKey.Get()
		secret, found, resolveErr := resolveSynchronizedSecret(ctx, h.dockerSecrets, createdPath, createdKey)
		if resolveErr != nil {
			slog.WarnContext(ctx, "failed to resolve synchronized Docker secret", slog.Any("error", resolveErr))
		} else if found {
			response.Secret = generated.NewOptSynchronizedSecretIdentity(generated.SynchronizedSecretIdentity{
				ID:   secret.ID,
				Name: secret.Name,
			})
		}
	}

	return response, nil
}

func resolveSynchronizedSecret(
	ctx context.Context,
	manager swarm.SecretManager,
	createdPath string,
	createdKey string,
) (swarm.Secret, bool, error) {
	createdPath = strings.Trim(strings.TrimSpace(createdPath), "/")
	createdKey = strings.TrimSpace(createdKey)
	if createdPath == "" {
		return swarm.Secret{}, false, nil
	}

	secrets, err := manager.List(ctx, swarm.ListSecretsFilter{
		Labels: map[string]string{secretlabels.ManagedLabel: "true"},
	})
	if err != nil {
		return swarm.Secret{}, false, err
	}

	externalPath := createdPath
	if createdKey != "" {
		externalPath += "/" + createdKey
	}

	matches := make([]swarm.Secret, 0, 1)
	for _, secret := range secrets {
		meta, parseErr := secretlabels.Parse(secret.Labels)
		if parseErr != nil {
			slog.ErrorContext(ctx, "invalid synchronized secret metadata",
				slog.String("secret.id", secret.ID), slog.Any("err", parseErr))
		}
		if !meta.IsParent(secret.Name) {
			continue
		}

		candidatePath := strings.Trim(meta.ExternalPath, "/")
		pathMatches := candidatePath == externalPath
		if createdKey == "" {
			pathMatches = pathMatches || strings.HasSuffix(candidatePath, "/"+externalPath)
		}
		if pathMatches {
			matches = append(matches, secret)
		}
	}

	if len(matches) != 1 {
		return swarm.Secret{}, false, nil
	}

	return matches[0], true, nil
}

func secretManagerSyncError(err error) error {
	return secretManagerError(err, secretManagerUnavailable(err))
}

func secretManagerUnavailable(err error) error {
	return withStatusError(http.StatusServiceUnavailable, "secret_manager_unavailable",
		"secret manager is unavailable", err)
}

func secretManagerError(err, fallback error) error {
	switch {
	case errors.Is(err, secretmanager.ErrNotFound):
		return withStatusError(http.StatusNotFound, "secret_manager_not_found", "secret manager not found", err)
	case errors.Is(err, secretmanager.ErrNotControllable):
		return withStatusError(http.StatusConflict, "secret_manager_not_controllable",
			"secret manager does not support this operation", err)
	case status.Code(err) == codes.Aborted:
		return withStatusError(http.StatusConflict, "secret_manager_conflict", "conflicting secret manager operation", err)
	case status.Code(err) == codes.DeadlineExceeded:
		return withStatusError(http.StatusGatewayTimeout, "secret_manager_timeout", "secret manager request timed out", err)
	case errors.Is(err, secretmanager.ErrUnavailable), status.Code(err) == codes.Unavailable:
		return secretManagerUnavailable(err)
	default:
		return fallback
	}
}
