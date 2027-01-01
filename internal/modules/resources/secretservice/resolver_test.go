package secretservice

import (
	"context"
	"fmt"
	"go.uber.org/mock/gomock"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	secretlabels "github.com/swarm-deploy/cloud-secrets/pkg/secret-labels"
	secretmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/model"
	secretstore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/modelstore"
	servicemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestResolverResolveServiceSecrets(t *testing.T) {
	t.Parallel()
	timestamp := time.Date(2026, time.October, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		reference  swarm.ServiceSecret
		wantSecret *secretmodel.Secret
	}{
		{
			name:      "resolves by id and preserves target",
			reference: swarm.ServiceSecret{SecretID: "secret-id", SecretName: "old-name", Target: "/run/secrets/db"},
			wantSecret: &secretmodel.Secret{
				ID: "secret-id", Name: "db-password", VersionID: 4,
				CreatedAt: timestamp, UpdatedAt: timestamp,
			},
		},
		{
			name:      "falls back to name for stale id",
			reference: swarm.ServiceSecret{SecretID: "stale-id", SecretName: "db-password"},
			wantSecret: &secretmodel.Secret{
				ID: "secret-id", Name: "db-password", VersionID: 4,
				CreatedAt: timestamp, UpdatedAt: timestamp,
			},
		},
		{
			name:       "keeps missing reference unresolved",
			reference:  swarm.ServiceSecret{SecretID: "missing-id", SecretName: "missing-name"},
			wantSecret: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			resolver := newTestResolver(t, []secretmodel.Secret{{
				ID: "secret-id", Name: "db-password", VersionID: 4,
				CreatedAt: timestamp, UpdatedAt: timestamp,
			}}, []servicemodel.Info{
				{Name: "api", Spec: swarm.ServiceSpec{Secrets: []swarm.ServiceSecret{tt.reference}}},
			})

			resolved, err := resolver.ResolveServiceSecrets(context.Background(), servicemodel.Info{
				Name: "api", Spec: swarm.ServiceSpec{Secrets: []swarm.ServiceSecret{tt.reference}},
			})
			require.NoError(t, err)
			require.Len(t, resolved, 1)
			assert.Equal(t, tt.reference, resolved[0].Reference)
			assert.Equal(t, tt.wantSecret, resolved[0].Secret)
		})
	}
}

func TestResolverResolveServiceSecretsReturnsAllReferencesOnStoreError(t *testing.T) {
	t.Parallel()

	secretDB, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	secrets := secretstore.NewSQLStore(secretDB)
	require.NoError(t, secretDB.Close())
	services := servicestore.NewSQLStore(testutil.OpenSQLite(t))
	references := []swarm.ServiceSecret{
		{SecretID: "first-id", SecretName: "first", Target: "/run/secrets/first"},
		{SecretID: "second-id", SecretName: "second", Target: "/run/secrets/second"},
	}
	resolver := NewResolver(services, secrets)

	resolved, err := resolver.ResolveServiceSecrets(t.Context(), servicemodel.Info{
		Spec: swarm.ServiceSpec{Secrets: references},
	})
	require.Error(t, err)
	require.Len(t, resolved, len(references))
	for index, reference := range references {
		assert.Equal(t, reference, resolved[index].Reference)
		assert.Nil(t, resolved[index].Secret)
	}
}

func TestResolverServicesUsingSecret(t *testing.T) {
	t.Parallel()

	secret := secretmodel.Secret{ID: "shared-id", Name: "shared-secret"}
	resolver := newTestResolver(t, []secretmodel.Secret{secret}, []servicemodel.Info{
		{
			Name: "worker",
			Spec: swarm.ServiceSpec{Secrets: []swarm.ServiceSecret{
				{SecretID: secret.ID, SecretName: secret.Name, Target: "/run/secrets/worker"},
			}},
		},
		{
			Name: "api",
			Spec: swarm.ServiceSpec{Secrets: []swarm.ServiceSecret{
				{SecretName: secret.Name, Target: "/run/secrets/api"},
			}},
		},
		{
			Name: "unrelated",
			Spec: swarm.ServiceSpec{Secrets: []swarm.ServiceSecret{
				{SecretID: "other", SecretName: "other"},
			}},
		},
	})

	usedBy, err := resolver.ServicesUsingSecret(t.Context(), secret)
	require.NoError(t, err)
	assert.Equal(t, []ServiceUsage{
		{Stack: "payments", Service: "api", Target: "/run/secrets/api"},
		{Stack: "payments", Service: "worker", Target: "/run/secrets/worker"},
	}, usedBy)
}

func TestResolverServicesUsingSecretUnused(t *testing.T) {
	t.Parallel()

	secret := secretmodel.Secret{ID: "unused-id", Name: "unused"}
	resolver := newTestResolver(t, []secretmodel.Secret{secret}, nil)

	usedBy, err := resolver.ServicesUsingSecret(t.Context(), secret)
	require.NoError(t, err)
	assert.Empty(t, usedBy)
}

func TestResolverServicesUsingSecretByLogicalPath(t *testing.T) {
	t.Parallel()

	logical := secretmodel.Secret{
		ID: "logical-id", Name: "database-password",
		LogicalPath: "database-password",
		Labels:      map[string]string{secretlabels.LogicalPathLabel: "database-password"},
	}
	version := secretmodel.Secret{
		ID: "version-id", Name: "database-password-v2",
		LogicalPath: "database-password",
		Labels:      map[string]string{secretlabels.LogicalPathLabel: "database-password"},
	}
	resolver := newTestResolver(t, []secretmodel.Secret{logical, version}, []servicemodel.Info{{
		Name: "api",
		Spec: swarm.ServiceSpec{Secrets: []swarm.ServiceSecret{{
			SecretID: version.ID, SecretName: version.Name, Target: "/run/secrets/database-password",
		}}},
	}})

	usedBy, err := resolver.ServicesUsingSecret(t.Context(), logical)
	require.NoError(t, err)
	assert.Equal(t, []ServiceUsage{{
		Stack: "payments", Service: "api", Target: "/run/secrets/database-password",
	}}, usedBy)
}

func TestResolverListSecretsWithUsageByLogicalPath(t *testing.T) {
	t.Parallel()

	logical := secretmodel.Secret{
		ID: "logical-id", Name: "database-password",
		LogicalPath: "database-password",
		Labels:      map[string]string{secretlabels.LogicalPathLabel: "database-password"},
	}
	version := secretmodel.Secret{
		ID: "version-id", Name: "database-password-v2",
		LogicalPath: "database-password",
		Labels:      map[string]string{secretlabels.LogicalPathLabel: "database-password"},
	}
	resolver := newTestResolver(t, []secretmodel.Secret{logical, version}, []servicemodel.Info{{
		Name: "api",
		Spec: swarm.ServiceSpec{Secrets: []swarm.ServiceSecret{{
			SecretID: version.ID, SecretName: version.Name, Target: "/run/secrets/database-password",
		}}},
	}})

	secrets, err := resolver.ListSecretsWithUsage(t.Context())
	require.NoError(t, err)
	require.Len(t, secrets, 2)
	for _, secret := range secrets {
		assert.Equal(t, []ServiceUsage{{
			Stack: "payments", Service: "api", Target: "/run/secrets/database-password",
		}}, secret.UsedBy)
	}
}

func newTestResolver(
	t *testing.T,
	secrets []secretmodel.Secret,
	services []servicemodel.Info,
) *Resolver {
	t.Helper()

	ctx := context.Background()
	db := testutil.OpenSQLite(t)
	secretStore := secretstore.NewSQLStore(db)
	for i := range secrets {
		if secrets[i].CreatedAt.IsZero() {
			secrets[i].CreatedAt = time.Now().UTC()
		}
		if secrets[i].UpdatedAt.IsZero() {
			secrets[i].UpdatedAt = secrets[i].CreatedAt
		}
	}
	require.NoError(t, secretStore.Replace(ctx, secrets))

	serviceStore := servicestore.NewSQLStore(db)
	require.NoError(t, serviceStore.ReplaceStack(ctx, "payments", services))

	return NewResolver(serviceStore, secretStore)
}

func TestResolveServiceSecretsBatchesIDsBeforeMissingNames(t *testing.T) {
	for _, count := range []int{2, 100} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			db := testutil.OpenSQLite(t)
			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			secrets := []secretmodel.Secret{
				{ID: "current", Name: "current-name", CreatedAt: now, UpdatedAt: now},
				{ID: "fallback", Name: "other", CreatedAt: now, UpdatedAt: now},
			}
			require.NoError(t, secretstore.NewSQLStore(db).Replace(t.Context(), secrets))
			reads := storage.NewMockDatabase(gomock.NewController(t))
			reads.EXPECT().Dialect().Return(db.Dialect()).AnyTimes()
			reads.EXPECT().Select(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(db.Select).Times(2)
			resolver := NewResolver(servicestore.NewSQLStore(db), secretstore.NewSQLStore(reads))
			refs := make([]swarm.ServiceSecret, count)
			for i := range refs {
				refs[i] = swarm.ServiceSecret{SecretID: "current", SecretName: "other", Target: fmt.Sprint(i)}
				if i%2 == 1 {
					refs[i].SecretID = "stale"
				}
			}
			got, err := resolver.ResolveServiceSecrets(t.Context(), servicemodel.Info{Spec: swarm.ServiceSpec{Secrets: refs}})
			require.NoError(t, err)
			require.Len(t, got, count)
			for i, item := range got {
				assert.Equal(t, refs[i], item.Reference)
				assert.Equal(t, &secrets[i%2], item.Secret)
			}
		})
	}
}
