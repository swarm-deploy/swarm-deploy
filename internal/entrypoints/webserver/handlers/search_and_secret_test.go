package handlers

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	secretmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/model"
	secretstore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secretservice"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	webroute "github.com/swarm-deploy/webroute/api"
)

func TestHandlerGetSecretByName(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	secretsReader := newSecretsStore(t, []secretmodel.Secret{
		{
			ID: "secret-id", Name: "db-password", VersionID: 7,
			CreatedAt: now.Add(-time.Hour), UpdatedAt: now, Driver: "vault",
			ExternalPath: "kv/prod/db-password", ExternalVersionID: "v12",
			Labels: map[string]string{
				"external_path": "kv/prod/db-password", "external_version_id": "v12", "scope": "production",
			},
		},
	})
	servicesStore := servicestore.NewSQLStore(testutil.OpenSQLite(t))
	require.NoError(t, servicesStore.ReplaceStack(t.Context(), "payments", []servicedomain.Info{{
		Name: "api",
		Spec: swarm.ServiceSpec{Secrets: []swarm.ServiceSecret{{
			SecretID: "secret-id", SecretName: "db-password", Target: "/run/secrets/db-password",
		}}},
	}}))
	h := &handler{
		secrets:         secretsReader,
		secretRelations: secretservice.NewResolver(servicesStore, secretsReader),
	}

	resp, err := h.GetSecretByName(context.Background(), generated.GetSecretByNameParams{Name: "db-password"})
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "secret-id", resp.ID)
	assert.Equal(t, "db-password", resp.Name)
	assert.Equal(t, int64(7), resp.VersionID)
	assert.True(t, resp.Driver.IsSet())
	assert.Equal(t, "vault", resp.Driver.Value)
	assert.True(t, resp.External.IsSet())
	assert.Equal(t, "kv/prod/db-password", resp.External.Value.Path.Value)
	assert.Equal(t, "v12", resp.External.Value.VersionID.Value)
	assert.True(t, resp.Labels.IsSet())
	assert.Equal(t, "production", resp.Labels.Value["scope"])
	require.Len(t, resp.UsedBy, 1)
	assert.Equal(t, "payments", resp.UsedBy[0].Stack)
	assert.Equal(t, "api", resp.UsedBy[0].Service)
	assert.Equal(t, "/run/secrets/db-password", resp.UsedBy[0].Target.Value)
}

func TestHandlerListSecretsIncludesServiceUsage(t *testing.T) {
	t.Parallel()

	secretsReader := newSecretsStore(t, []secretmodel.Secret{{ID: "secret-id", Name: "db-password"}})
	servicesStore := servicestore.NewSQLStore(testutil.OpenSQLite(t))
	require.NoError(t, servicesStore.ReplaceStack(t.Context(), "payments", []servicedomain.Info{{
		Name: "api",
		Spec: swarm.ServiceSpec{Secrets: []swarm.ServiceSecret{{
			SecretID: "secret-id", SecretName: "db-password", Target: "/run/secrets/db-password",
		}}},
	}}))
	h := &handler{
		secrets:         secretsReader,
		secretRelations: secretservice.NewResolver(servicesStore, secretsReader),
	}

	resp, err := h.ListSecrets(t.Context())
	require.NoError(t, err)
	require.Len(t, resp.Secrets, 1)
	require.Len(t, resp.Secrets[0].UsedBy, 1)
	assert.Equal(t, "payments", resp.Secrets[0].UsedBy[0].Stack)
	assert.Equal(t, "api", resp.Secrets[0].UsedBy[0].Service)
	assert.Equal(t, "/run/secrets/db-password", resp.Secrets[0].UsedBy[0].Target.Value)
}

func TestHandlerListSecretsReturnsSecretsWhenUsageResolutionFails(t *testing.T) {
	t.Parallel()

	secrets := newSecretsStore(t, []secretmodel.Secret{{ID: "secret-id", Name: "db-password"}})
	serviceDB, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	services := servicestore.NewSQLStore(serviceDB)
	require.NoError(t, serviceDB.Close())
	h := &handler{secretRelations: secretservice.NewResolver(services, secrets)}

	resp, err := h.ListSecrets(t.Context())
	require.NoError(t, err)
	require.Len(t, resp.Secrets, 1)
	assert.Equal(t, "db-password", resp.Secrets[0].Name)
	assert.Empty(t, resp.Secrets[0].UsedBy)
}

func TestHandlerGetSecretReturnsSecretWhenUsageResolutionFails(t *testing.T) {
	t.Parallel()

	secrets := newSecretsStore(t, []secretmodel.Secret{{ID: "secret-id", Name: "db-password"}})
	serviceDB, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	services := servicestore.NewSQLStore(serviceDB)
	require.NoError(t, serviceDB.Close())
	h := &handler{
		secrets:         secrets,
		secretRelations: secretservice.NewResolver(services, secrets),
	}

	resp, err := h.GetSecretByName(t.Context(), generated.GetSecretByNameParams{Name: "db-password"})
	require.NoError(t, err)
	assert.Equal(t, "db-password", resp.Name)
	assert.Empty(t, resp.UsedBy)
}

func TestHandlerGetSecretByName_NotFound(t *testing.T) {
	t.Parallel()

	secretsReader := newSecretsStore(t, []secretmodel.Secret{{Name: "known-secret"}})
	h := &handler{
		secrets: secretsReader,
	}

	_, err := h.GetSecretByName(context.Background(), generated.GetSecretByNameParams{Name: "unknown-secret"})
	require.Error(t, err)

	var sErr *statusError
	require.True(t, errors.As(err, &sErr))
	assert.Equal(t, 404, sErr.StatusCode())
}

func TestHandlerSearch_PriorityAndDedupe(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	servicesStore := servicestore.NewSQLStore(testutil.OpenSQLite(t))
	require.NoError(t, servicesStore.ReplaceStack(ctx, "payments", []servicedomain.Info{
		{
			Name:     "api-app",
			Metadata: servicedomain.Metadata{Type: "application"},
			WebRoutes: []webroute.WebRoute{
				{From: webroute.Address{Domain: "api-app.example.com", Address: "10.10.0.5", Port: "443"}},
			},
		},
		{
			Name:     "billing",
			Metadata: servicedomain.Metadata{Type: "application"},
			WebRoutes: []webroute.WebRoute{
				{From: webroute.Address{Domain: "billing.example.com", Address: "10.10.0.7", Port: "443"}},
			},
		},
	}))

	secretsReader := newSecretsStore(t, []secretmodel.Secret{{Name: "api-app-secret"}})
	h := &handler{
		stackProvider: newConfigWithStacks(t, []config.StackSpec{}),
		services:      servicesStore,
		secrets:       secretsReader,
	}

	resp, err := h.Search(context.Background(), generated.SearchParams{Query: "api-app"})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)

	assert.Equal(t, generated.SearchResultMatchServiceName, resp.Results[0].Match)
	assert.Equal(t, generated.SearchResultKindService, resp.Results[0].Kind)
	assert.Equal(t, "api-app", resp.Results[0].Label)

	assert.Equal(t, generated.SearchResultMatchSecretName, resp.Results[1].Match)
	assert.Equal(t, generated.SearchResultKindSecret, resp.Results[1].Kind)
	assert.Equal(t, "api-app-secret", resp.Results[1].Label)
}

func TestHandlerSearch_StacksFromConfigurationAndCatalog(t *testing.T) {
	t.Parallel()

	services := servicestore.NewSQLStore(testutil.OpenSQLite(t))
	_, err := services.ReplaceUnmanagedSnapshot(t.Context(), []servicedomain.Info{
		{Stack: "prod-external", Name: "api"},
		{Stack: "prod-external", Name: "worker"},
		{Name: "standalone"},
	})
	require.NoError(t, err)
	require.NoError(t, services.ReplaceStack(t.Context(), "prod-shared", []servicedomain.Info{{Name: "api"}}))
	h := &handler{
		stackProvider: newConfigWithStacks(t, []config.StackSpec{
			{Name: "prod-shared", ComposeFile: "shared.yaml"},
			{Name: "prod-config", ComposeFile: "config.yaml"},
		}),
		services: services,
	}

	for _, tt := range []struct {
		name  string
		query string
		want  []string
	}{
		{name: "configured stack without services", query: "prod-config", want: []string{"prod-config"}},
		{name: "external stack appears once", query: "prod-external", want: []string{"prod-external"}},
		{name: "configured and catalog stack deduplicated", query: "prod-shared", want: []string{"prod-shared"}},
		{name: "configured order retained before catalog additions", query: "prod", want: []string{"prod-shared", "prod-config", "prod-external"}},
		{name: "case insensitive trimmed query", query: "  PROD-EXTERNAL  ", want: []string{"prod-external"}},
		{name: "standalone has no stack result", query: "standalone"},
		{name: "nonmatching stacks excluded", query: "absent"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			response, searchErr := h.Search(t.Context(), generated.SearchParams{Query: tt.query})
			require.NoError(t, searchErr)
			var names []string
			for _, result := range response.Results {
				if result.Kind != generated.SearchResultKindStack {
					continue
				}
				assert.Equal(t, generated.SearchResultMatchStackName, result.Match)
				assert.Equal(t, generated.NewOptString(result.Label), result.Stack)
				names = append(names, result.Label)
			}
			assert.Equal(t, tt.want, names)
		})
	}
}

func newSecretsStore(t *testing.T, secrets []secretmodel.Secret) *secretstore.SQLStore {
	t.Helper()
	for i := range secrets {
		if secrets[i].CreatedAt.IsZero() {
			secrets[i].CreatedAt = time.Now().UTC()
		}
		if secrets[i].UpdatedAt.IsZero() {
			secrets[i].UpdatedAt = secrets[i].CreatedAt
		}
	}
	store := secretstore.NewSQLStore(testutil.OpenSQLite(t))
	require.NoError(t, store.Replace(t.Context(), secrets))
	return store
}
