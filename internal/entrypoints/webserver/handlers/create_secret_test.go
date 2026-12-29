package handlers

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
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
	h := &handler{dockerSecrets: manager}

	response, err := h.CreateSecret(context.Background(), &generated.CreateSecretRequest{
		Name:        "my-app-db-password",
		Value:       "exact\nsecret\nvalue",
		Description: generated.NewOptString("Database password"),
	})

	require.NoError(t, err)
	assert.Equal(t, &generated.CreateSecretResponse{ID: "secret-id", Name: "my-app-db-password"}, response)
}

func TestHandlerCreateSecretValidation(t *testing.T) {
	t.Parallel()

	h := &handler{dockerSecrets: swarm.NewMockSecretManager(gomock.NewController(t))}
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)
	for _, tc := range []struct {
		name, body, code string
	}{
		{"empty name", `{"name":"","value":"private"}`, "invalid_argument"},
		{"long name", `{"name":"` + strings.Repeat("x", 65) + `","value":"private"}`, "invalid_argument"},
		{"invalid name", `{"name":"invalid name","value":"private"}`, "invalid_secret_name"},
		{"empty value", `{"name":"valid-name","value":""}`, "invalid_argument"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/secrets", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, req)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			var failure generated.ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &failure))
			assert.Equal(t, tc.code, failure.ErrorCode)
			assert.NotEmpty(t, failure.ErrorMessage)
			assert.NotContains(t, rec.Body.String(), "private")
		})
	}
}

func TestHandlerCreateSecretDuplicate(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	manager := swarm.NewMockSecretManager(ctrl)
	manager.EXPECT().Create(gomock.Any(), gomock.Any()).Return("", fmt.Errorf("create secret: %w", swarm.ErrSecretAlreadyExists))
	h := &handler{dockerSecrets: manager}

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
