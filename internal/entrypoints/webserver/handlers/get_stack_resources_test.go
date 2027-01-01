package handlers

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	resourcenetwork "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/network"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestGetStackResourcesMetadata(t *testing.T) {
	t.Parallel()
	for _, empty := range []bool{false, true} {
		t.Run(map[bool]string{false: "owned metadata", true: "empty arrays"}[empty], func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			networks := resourcenetwork.NewMockRepository(ctrl)
			secrets := swarm.NewMockSecretManager(ctrl)
			configs := swarm.NewMockConfigManager(ctrl)
			owned := map[string]string{labelsdict.StackNamespace: "app"}
			foreign := map[string]string{labelsdict.StackNamespace: "other"}
			netItems := []resourcenetwork.Info{}
			secretItems := []swarm.Secret{{ID: "foreign", Name: "other", Labels: foreign}, {ID: "prefix", Name: "app_external"}}
			configItems := []swarm.Config{{ID: "foreign", Name: "other", Labels: foreign}, {ID: "prefix", Name: "app_external"}}
			if !empty {
				netItems = append(netItems, resourcenetwork.Info{
					ID: "net", Name: "app_default", Stack: "app", Driver: "overlay", Scope: "swarm",
				})
				secretItems = append(secretItems, swarm.Secret{ID: "sec", Name: "app_password", Labels: owned})
				configItems = append(configItems, swarm.Config{ID: "cfg-z", Name: "z-config", Labels: owned, Data: []byte("DO_NOT_LEAK")}, swarm.Config{ID: "cfg-a", Name: "a-config", Labels: owned})
			}
			networks.EXPECT().ReadAll(gomock.Any(), resourcenetwork.Filter{Stacks: []string{"app"}}).Return(netItems, nil)
			secrets.EXPECT().List(gomock.Any(), swarm.ListSecretsFilter{StackName: "app"}).Return(secretItems, nil)
			configs.EXPECT().List(gomock.Any(), swarm.ListConfigsFilter{StackName: "app"}).Return(configItems, nil)
			h := &handler{
				stackProvider: newConfigWithStacks(t, []config.StackSpec{{Name: "app", ComposeFile: "app.yaml"}}),
				networks:      networks, dockerSecrets: secrets, dockerConfigs: configs,
			}
			response, err := h.GetStackResources(t.Context(), generated.GetStackResourcesParams{Stack: "app"})
			require.NoError(t, err)
			result := response.(*generated.StackResourcesResponse)
			encoded, err := json.Marshal(result)
			require.NoError(t, err)
			if empty {
				assert.JSONEq(t, `{"networks":[],"secrets":[],"configs":[]}`, string(encoded))
			} else {
				require.Len(t, result.Networks, 1)
				assert.Equal(t, "app", result.Networks[0].StackName.Value)
				assert.Equal(t, []generated.StackResourceInfo{{ID: "sec", Name: "app_password"}}, result.Secrets)
				assert.Equal(t, []generated.StackResourceInfo{{ID: "cfg-a", Name: "a-config"}, {ID: "cfg-z", Name: "z-config"}}, result.Configs)
			}
			assert.NotContains(t, string(encoded), "DO_NOT_LEAK")
			assert.NotContains(t, string(encoded), `"data"`)
			assert.NotContains(t, string(encoded), "app_external")
		})
	}
}

func TestGetStackResourcesErrors(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"unknown stack", "networks", "secrets", "configs"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			networks := resourcenetwork.NewMockRepository(ctrl)
			secrets := swarm.NewMockSecretManager(ctrl)
			configs := swarm.NewMockConfigManager(ctrl)
			unavailable := errors.New("docker unavailable")
			h := &handler{
				stackProvider: newConfigWithStacks(t, []config.StackSpec{{Name: "app", ComposeFile: "app.yaml"}}),
				networks:      networks, dockerSecrets: secrets, dockerConfigs: configs,
			}
			name := "app"
			if stage == "unknown stack" {
				name = "unknown"
				services := servicestore.NewMockStore(ctrl)
				services.EXPECT().Exists(gomock.Any(), servicedomain.Filter{Stacks: []string{name}}).Return(false, nil)
				h.services = services
			} else if stage == "networks" {
				networks.EXPECT().ReadAll(gomock.Any(), resourcenetwork.Filter{Stacks: []string{name}}).Return(nil, unavailable)
			} else {
				networks.EXPECT().ReadAll(gomock.Any(), resourcenetwork.Filter{Stacks: []string{name}}).Return(nil, nil)
				if stage == "secrets" {
					secrets.EXPECT().List(gomock.Any(), swarm.ListSecretsFilter{StackName: name}).Return(nil, unavailable)
				} else {
					secrets.EXPECT().List(gomock.Any(), swarm.ListSecretsFilter{StackName: name}).Return(nil, nil)
					configs.EXPECT().List(gomock.Any(), swarm.ListConfigsFilter{StackName: name}).Return(nil, unavailable)
				}
			}
			result, err := h.GetStackResources(context.Background(), generated.GetStackResourcesParams{Stack: name})
			require.Error(t, err)
			assert.Nil(t, result, "an API failure must not become partial or zero resource counts")
			if stage == "unknown stack" {
				var status *statusError
				require.ErrorAs(t, err, &status)
				assert.Equal(t, http.StatusNotFound, status.StatusCode())
			} else {
				assert.ErrorIs(t, err, unavailable)
			}
		})
	}
}

func TestGetStackResourcesCatalogOnly(t *testing.T) {
	ctrl := gomock.NewController(t)
	services := servicestore.NewSQLStore(testutil.OpenSQLite(t))
	require.NoError(t, services.ReplaceStack(t.Context(), "legacy", []servicedomain.Info{{Name: "api"}}))
	networks := resourcenetwork.NewMockRepository(ctrl)
	secrets := swarm.NewMockSecretManager(ctrl)
	configs := swarm.NewMockConfigManager(ctrl)
	networks.EXPECT().ReadAll(gomock.Any(), resourcenetwork.Filter{Stacks: []string{"legacy"}}).Return(nil, nil)
	secrets.EXPECT().List(gomock.Any(), swarm.ListSecretsFilter{StackName: "legacy"}).Return(nil, nil)
	configs.EXPECT().List(gomock.Any(), swarm.ListConfigsFilter{StackName: "legacy"}).Return(nil, nil)
	h := &handler{stackProvider: newConfigWithStacks(t, nil), services: services, networks: networks, dockerSecrets: secrets, dockerConfigs: configs}
	response, err := h.GetStackResources(t.Context(), generated.GetStackResourcesParams{Stack: "legacy"})
	require.NoError(t, err)
	encoded, err := json.Marshal(response)
	require.NoError(t, err)
	assert.JSONEq(t, `{"networks":[],"secrets":[],"configs":[]}`, string(encoded))
	_, err = h.GetStackResources(t.Context(), generated.GetStackResourcesParams{Stack: "leg"})
	assertHTTPStatusError(t, err, http.StatusNotFound)
}

func TestGetStackResourcesCatalogReadFailure(t *testing.T) {
	services := servicestore.NewMockStore(gomock.NewController(t))
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	services.EXPECT().Exists(gomock.Any(), servicedomain.Filter{Stacks: []string{"app"}}).Return(false, errors.New("catalog read failed: password=private"))
	h := &handler{stackProvider: newConfigWithStacks(t, nil), services: services}
	_, err := h.GetStackResources(t.Context(), generated.GetStackResourcesParams{Stack: "app"})
	require.Error(t, err)
	failure := h.NewError(t.Context(), err)
	assert.Equal(t, 500, failure.StatusCode)
	assert.Equal(t, generated.ErrorResponse{ErrorCode: "internal_error", ErrorMessage: "Internal Server Error"}, failure.Response)
	assert.Equal(t, 1, strings.Count(logs.String(), "catalog read failed"))
	assert.NotContains(t, logs.String(), "private")
}

func TestGetStackResourcesDockerUnavailable(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	networks := resourcenetwork.NewMockRepository(ctrl)
	secrets := swarm.NewMockSecretManager(ctrl)
	networks.EXPECT().ReadAll(gomock.Any(), resourcenetwork.Filter{Stacks: []string{"app"}}).Return(nil, nil)
	secrets.EXPECT().List(gomock.Any(), swarm.ListSecretsFilter{StackName: "app"}).
		Return(nil, swarm.NewDockerUnavailableError(errors.New("private diagnostic")))
	h := &handler{
		stackProvider: newConfigWithStacks(t, []config.StackSpec{{Name: "app", ComposeFile: "app.yaml"}}),
		networks:      networks, dockerSecrets: secrets,
	}
	_, err := h.GetStackResources(t.Context(), generated.GetStackResourcesParams{Stack: "app"})
	require.Error(t, err)
	failure := h.NewError(t.Context(), err)
	assert.Equal(t, 503, failure.StatusCode)
	assert.Equal(t, generated.ErrorResponse{ErrorCode: "docker_unavailable", ErrorMessage: "Docker API is unavailable"}, failure.Response)
}
