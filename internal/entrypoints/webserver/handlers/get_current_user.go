package handlers

import (
	"context"
	"net/http"
	"strings"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
)

func (h *handler) GetCurrentUser(ctx context.Context) (*generated.CurrentUserResponse, error) {
	user, ok := security.UserFromContext(ctx)
	if !ok {
		return nil, withStatusError(http.StatusUnauthorized, "unauthorized", "user is not authenticated", nil)
	}

	name := strings.TrimSpace(user.Name)
	if name == "" {
		return nil, withStatusError(http.StatusUnauthorized, "unauthorized", "user name is empty", nil)
	}

	return &generated.CurrentUserResponse{
		Name: name,
	}, nil
}
