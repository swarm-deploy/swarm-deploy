package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	servicemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	serviceType "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/stype"
	webroute "github.com/swarm-deploy/webroute/api"
)

func TestToGeneratedStack(t *testing.T) {
	t.Parallel()

	stackCfg := config.StackSpec{
		Name:        "payments",
		ComposeFile: "stacks/payments.yaml",
	}

	testCases := []struct {
		name              string
		stack             model.Stack
		exists            bool
		expectedSynced    int64
		expectedOutOfSync int64
	}{
		{
			name: "uses persisted aggregated status",
			stack: model.Stack{
				Status: model.StackStatus{
					Synced:      3,
					OutOfSynced: 1,
				},
			},
			exists:            true,
			expectedSynced:    3,
			expectedOutOfSync: 1,
		},
		{
			name: "rebuilds status from legacy service state",
			stack: model.Stack{
				Services: map[string]model.Service{
					"api": {
						SyncStatus: model.SyncStatusSynced,
					},
					"worker": {
						SyncStatus: model.SyncStatusOutOfSync,
					},
				},
			},
			exists:            true,
			expectedSynced:    1,
			expectedOutOfSync: 1,
		},
		{
			name:              "returns zero counters when state is missing",
			exists:            false,
			expectedSynced:    0,
			expectedOutOfSync: 0,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			stack := toGeneratedStack(stackCfg, testCase.stack, testCase.exists)

			assert.Equal(t, testCase.expectedSynced, stack.Status.Synced, "unexpected synced counter")
			assert.Equal(t, testCase.expectedOutOfSync, stack.Status.OutOfSynced, "unexpected out-of-sync counter")
		})
	}
}

func TestToGeneratedServiceInfo(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		serviceInfo    servicemodel.Info
		runtime        model.Runtime
		expectedStatus string
		expectedError  string
		expectedType   generated.ServiceInfoType
		expectedTitle  string
	}{
		{
			name: "returns synced status from runtime state",
			serviceInfo: servicemodel.Info{
				Name:     "api",
				Stack:    "payments",
				Metadata: servicemodel.Metadata{Type: serviceType.Application},
			},
			runtime: model.Runtime{
				Stacks: map[string]model.Stack{
					"payments": {
						Services: map[string]model.Service{
							"api": {
								SyncStatus: model.SyncStatusSynced,
							},
						},
					},
				},
			},
			expectedStatus: "Synced",
			expectedError:  "",
			expectedType:   generated.ServiceInfoTypeApplication,
			expectedTitle:  "Application",
		},
		{
			name: "returns out-of-sync status from runtime state",
			serviceInfo: servicemodel.Info{
				Name:     "api",
				Stack:    "payments",
				Metadata: servicemodel.Metadata{Type: serviceType.CronManager},
			},
			runtime: model.Runtime{
				Stacks: map[string]model.Stack{
					"payments": {
						Services: map[string]model.Service{
							"api": {
								SyncStatus: model.SyncStatusOutOfSync,
								SyncError:  "Service image differs",
							},
						},
					},
				},
			},
			expectedStatus: "OutOfSync",
			expectedError:  "Service image differs",
			expectedType:   generated.ServiceInfoTypeCronManager,
			expectedTitle:  "Cron Manager",
		},
		{
			name: "returns unknown when runtime state is missing",
			serviceInfo: servicemodel.Info{
				Name:     "api",
				Stack:    "payments",
				Metadata: servicemodel.Metadata{Type: serviceType.SecretManager},
			},
			runtime:        model.Runtime{},
			expectedStatus: "unknown",
			expectedError:  "",
			expectedType:   generated.ServiceInfoTypeSecretManager,
			expectedTitle:  "Secret Manager",
		},
		{
			name: "returns self-heal failure details as out of sync",
			serviceInfo: servicemodel.Info{
				Name:     "api",
				Stack:    "payments",
				Metadata: servicemodel.Metadata{Type: serviceType.Application},
			},
			runtime: model.Runtime{Stacks: map[string]model.Stack{
				"payments": {Services: map[string]model.Service{
					"api": {SyncStatus: model.SyncStatusOutOfSync, SyncError: "Self Heal Failed"},
				}},
			}},
			expectedStatus: "OutOfSync",
			expectedError:  "Self Heal Failed",
			expectedType:   generated.ServiceInfoTypeApplication,
			expectedTitle:  "Application",
		},
		{
			name: "returns MCP type and title",
			serviceInfo: servicemodel.Info{
				Name:     "postgres-mcp",
				Stack:    "platform",
				Metadata: servicemodel.Metadata{Type: serviceType.MCP},
			},
			runtime:        model.Runtime{},
			expectedStatus: "unknown",
			expectedError:  "",
			expectedType:   generated.ServiceInfoTypeMcp,
			expectedTitle:  "MCP",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			serviceRow := toGeneratedServiceInfo(testCase.serviceInfo, testCase.runtime)

			assert.Equal(t, testCase.expectedStatus, string(serviceRow.SyncStatus), "unexpected sync status")
			assert.Equal(t, testCase.expectedError, serviceRow.SyncError.Value, "unexpected sync error")
			assert.Equal(t, testCase.expectedType, serviceRow.Type, "unexpected service type")
			assert.Equal(t, testCase.expectedTitle, serviceRow.TypeTitle, "unexpected service type title")
		})
	}
}

func TestServiceCatalogIdentityMapping(t *testing.T) {
	for _, managed := range []bool{false, true} {
		info := servicemodel.Info{Name: "api", Stack: "app", DockerID: "docker-id", FullName: "app_api", Managed: managed}
		result := toGeneratedServiceInfo(info, model.Runtime{})
		assert.Equal(t, info.DockerID, result.DockerID)
		assert.Equal(t, info.FullName, result.FullName)
		assert.Equal(t, managed, result.Managed)
	}
}

func TestNginxPublicAddresses(t *testing.T) {
	from := webroute.Address{Domain: "api.test", Address: "api.test/"}
	routes := []webroute.WebRoute{
		{Provider: webroute.ProviderNameNginx, From: from, To: &webroute.Address{Domain: "blue"}},
		{Provider: webroute.ProviderNameNginx, From: from, To: &webroute.Address{Domain: "green"}},
		{Provider: webroute.ProviderNameNginx, To: &webroute.Address{Domain: "fallback"}},
		{Provider: webroute.ProviderNameIngressGen, From: from},
	}
	endpoint := generated.WebRoute{Domain: "api.test", Address: "api.test/"}
	assert.Equal(t, []generated.WebRoute{endpoint, endpoint}, toGeneratedWebRoutes(routes))
}
