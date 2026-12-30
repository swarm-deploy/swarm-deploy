package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestHandlerCreateSecret(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	manager := swarm.NewMockSecretManager(ctrl)
	manager.EXPECT().Create(gomock.Any(), swarm.CreateSecretRequest{
		Name:   "my-app-db-password",
		Data:   []byte("exact\nsecret\nvalue"),
		Labels: map[string]string{"description": "Database password"},
	}).Return("secret-id", nil)
	publisher := dispatcher.NewMockDispatcher(ctrl)
	publisher.EXPECT().Publish(gomock.Any(), &events.SecretCreated{
		SecretID: "secret-id", SecretName: "my-app-db-password", Username: "alice",
	}).Return(nil)
	h := &handler{dockerSecrets: manager, eventDispatcher: dispatcher.NewEnrichableDispatcher(security.EnrichEvent(), publisher)}
	ctx := security.ContextWithUser(t.Context(), security.User{Name: "alice"})

	response, err := h.CreateSecret(ctx, &generated.CreateSecretRequest{
		Name:        "my-app-db-password",
		Value:       "exact\nsecret\nvalue",
		Description: generated.NewOptString("Database password"),
	})

	require.NoError(t, err)
	assert.Equal(t, &generated.CreateSecretResponse{ID: "secret-id", Name: "my-app-db-password"}, response)
}

func TestCreateSecretPreservesSuccessOnPublicationFailure(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	manager := swarm.NewMockSecretManager(ctrl)
	manager.EXPECT().Create(gomock.Any(), gomock.Any()).Return("id-1", nil)
	publisher := dispatcher.NewMockDispatcher(ctrl)
	publisher.EXPECT().Publish(gomock.Any(), &events.SecretCreated{SecretID: "id-1", SecretName: "db"}).
		Return(errors.New("outbox unavailable"))
	h := &handler{dockerSecrets: manager, eventDispatcher: publisher}

	response, err := h.CreateSecret(t.Context(), &generated.CreateSecretRequest{Name: "db", Value: "private"})
	require.NoError(t, err)
	assert.Equal(t, &generated.CreateSecretResponse{ID: "id-1", Name: "db"}, response)
}

func TestHandlerCreateSecretValidation(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	h := &handler{dockerSecrets: swarm.NewMockSecretManager(ctrl), eventDispatcher: dispatcher.NewMockDispatcher(ctrl)}
	for _, tc := range []struct{ name, secret, value, code string }{
		{"empty name", "", "private", "invalid_argument"},
		{"long name", strings.Repeat("x", 65), "private", "invalid_argument"},
		{"invalid name", "invalid name", "private", "invalid_secret_name"},
		{"empty value", "valid-name", "", "invalid_argument"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := &generated.CreateSecretRequest{Name: tc.secret, Value: tc.value}
			if tc.code == "invalid_argument" {
				require.Error(t, req.Validate())
				return
			}
			_, err := h.CreateSecret(t.Context(), req)
			assertHTTPStatusError(t, err, http.StatusBadRequest)
			failure := h.NewError(t.Context(), err).Response
			assert.Equal(t, tc.code, failure.ErrorCode)
			assert.NotEmpty(t, failure.ErrorMessage)
			assert.NotContains(t, failure.ErrorMessage, "private")
		})
	}
}

func TestHandlerCreateSecretDuplicate(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	manager := swarm.NewMockSecretManager(ctrl)
	manager.EXPECT().Create(gomock.Any(), gomock.Any()).Return("", fmt.Errorf("create secret: %w", swarm.ErrSecretAlreadyExists))
	h := &handler{dockerSecrets: manager, eventDispatcher: dispatcher.NewMockDispatcher(ctrl)}

	_, err := h.CreateSecret(context.Background(), &generated.CreateSecretRequest{Name: "duplicate", Value: "value"})

	require.Error(t, err)
	assertHTTPStatusError(t, err, 409)
}

func assertHTTPStatusError(t *testing.T, err error, expected int) {
	t.Helper()

	statusErr, ok := err.(*statusError)
	require.True(t, ok)
	assert.Equal(t, expected, statusErr.StatusCode())
}
