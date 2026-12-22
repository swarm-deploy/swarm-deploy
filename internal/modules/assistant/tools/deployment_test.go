package tools

import (
	"encoding/json/v2"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestDeploymentToolsListFilterPaginationAndSafeDetail(t *testing.T) {
	db := testutil.OpenSQLite(t)
	publisher := &dispatcher.NopDispatcher{}
	service := deploymentcontroller.NewService(db, publisher)
	store := deploymentstore.NewStore(db)
	failedIDs := make([]string, 0, 3)
	for index, stack := range []string{"api", "other", "api", "api"} {
		file := deploymentToolCompose(index)
		attempt, err := service.StartIfChanged(
			t.Context(), stack, string(rune('a'+index)), file, true, deploymentcontroller.StartOptions{TargetServices: file.Compose.Services.Names()},
		)
		require.NoError(t, err)
		if index == 1 {
			require.NoError(t, service.Complete(t.Context(), attempt.ID, deploymentcontroller.Completion{
				Outcome: deploymentcontroller.CompletionSucceeded,
			}))
			continue
		}
		failedIDs = append(failedIDs, attempt.DeploymentID)
		require.NoError(t, service.Complete(t.Context(), attempt.ID, deploymentcontroller.Completion{
			Outcome:    deploymentcontroller.CompletionApplyFailed,
			Diagnostic: errors.New("registry request failed: token=private-value"),
		}))
	}
	running, err := service.StartIfChanged(
		t.Context(), "running", "running", deploymentToolCompose(10), true, deploymentcontroller.StartOptions{TargetServices: deploymentToolCompose(10).Compose.Services.Names()},
	)
	require.NoError(t, err)
	require.NotNil(t, running)
	interrupted, err := service.StartIfChanged(
		t.Context(), "interrupted", "interrupted", deploymentToolCompose(11), true, deploymentcontroller.StartOptions{TargetServices: deploymentToolCompose(11).Compose.Services.Names()},
	)
	require.NoError(t, err)
	require.NoError(t, service.Complete(t.Context(), interrupted.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionProcessInterrupted,
	}))
	require.NotNil(t, interrupted)

	list := NewDeploymentList(store)
	// Failed services need discovery even when they never entered the success catalog.
	for _, name := range []string{"api", "missing"} {
		result, listErr := list.Execute(t.Context(), routing.Request{Payload: deploymentListRequest{Service: name}})
		require.NoError(t, listErr)
		encoded, marshalErr := json.Marshal(result.Payload)
		require.NoError(t, marshalErr)
		if name == "missing" {
			assert.NotContains(t, string(encoded), failedIDs[0])
		} else {
			assert.Contains(t, string(encoded), failedIDs[0])
		}
	}
	limit := 2
	first, err := list.Execute(t.Context(), routing.Request{Payload: deploymentListRequest{
		Stack: "api", Limit: &limit,
	}})
	require.NoError(t, err)
	firstPayload := first.Payload.(deploymentListResponse)
	require.Len(t, firstPayload.Deployments, 2)
	assert.Equal(t, "newest_first", firstPayload.Order)
	assert.Equal(t, firstPayload.Deployments[0].ID, firstPayload.LatestDeploymentID)
	require.NotEmpty(t, firstPayload.NextCursor)
	for _, item := range firstPayload.Deployments {
		assert.Equal(t, "api", item.Stack)
		assert.NotNil(t, item.DurationMS)
	}
	second, err := list.Execute(t.Context(), routing.Request{Payload: deploymentListRequest{
		Stack: "api", Limit: &limit, Cursor: firstPayload.NextCursor,
	}})
	require.NoError(t, err)
	secondPayload := second.Payload.(deploymentListResponse)
	require.Len(t, secondPayload.Deployments, 1)
	assert.Equal(t, "newest_first", secondPayload.Order)
	assert.Empty(t, secondPayload.LatestDeploymentID)
	assert.Empty(t, secondPayload.NextCursor)

	statuses := []deploymentmodel.Status{deploymentmodel.Running, deploymentmodel.Succeeded, deploymentmodel.Interrupted, deploymentmodel.Superseded}
	for _, status := range statuses {
		t.Run(string(status), func(t *testing.T) {
			response, listErr := list.Execute(t.Context(), routing.Request{Payload: deploymentListRequest{Status: string(status)}})
			require.NoError(t, listErr)
			payload := response.Payload.(deploymentListResponse)
			require.NotEmpty(t, payload.Deployments)
			for _, item := range payload.Deployments {
				assert.Equal(t, status, item.Status)
			}
		})
	}

	detail, err := NewDeploymentGet(store).Execute(t.Context(), routing.Request{Payload: deploymentGetRequest{ID: failedIDs[0]}})
	require.NoError(t, err)
	encoded, err := json.Marshal(detail.Payload)
	require.NoError(t, err)
	jsonResult := string(encoded)
	assert.Contains(t, jsonResult, `"error_diagnostic":"registry request failed: token=****"`)
	assert.Contains(t, jsonResult, `"redacted":true`)
	assert.NotContains(t, jsonResult, "private-value")
	assert.NotContains(t, jsonResult, "plaintext-secret")
	assert.NotContains(t, jsonResult, "configuration")
	assert.NotContains(t, jsonResult, "compose")
	assert.NotContains(t, jsonResult, "fingerprints")

	historical, err := NewDeploymentGet(store).Execute(t.Context(), routing.Request{Payload: deploymentGetRequest{
		ID: failedIDs[0], IncludeConfiguration: true,
	}})
	require.NoError(t, err)
	encoded, err = json.Marshal(historical.Payload)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), "configuration_yaml")
	assert.Contains(t, string(encoded), "api:a")
	assert.NotContains(t, string(encoded), "api:d")
	assert.NotContains(t, string(encoded), "plaintext-secret")
	assert.Contains(t, string(encoded), "API_TOKEN=****")
}

func TestDeploymentToolsValidateLimitsStatusAndNotFound(t *testing.T) {
	store := deploymentstore.NewStore(testutil.OpenSQLite(t))
	list := NewDeploymentList(store)
	for _, request := range []deploymentListRequest{
		{Status: "unknown"},
		{Limit: intPointer(0)},
		{Limit: intPointer(maxDeploymentLimit + 1)},
	} {
		_, err := list.Execute(t.Context(), routing.Request{Payload: request})
		require.Error(t, err)
	}
	_, err := NewDeploymentGet(store).Execute(t.Context(), routing.Request{Payload: deploymentGetRequest{ID: "missing"}})
	require.ErrorIs(t, err, deploymentstore.ErrNotFound)
}

func deploymentToolCompose(index int) compose.File {
	return compose.File{Path: "stack.yaml", Compose: compose.Compose{Services: compose.Services{{
		Name: "api", Image: "api:" + string(rune('a'+index)),
		Environment: compose.Environment{Map: map[string]string{"API_TOKEN": "plaintext-secret"}},
	}}}}
}

func TestDeploymentGetAllowed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tools []string
		want  bool
	}{
		{name: "all tools by default", want: true},
		{name: "deployment details enabled", tools: []string{"deployment_list", " deployment_get "}, want: true},
		{name: "list only", tools: []string{"deployment_list"}},
		{name: "service diagnostics only", tools: []string{"target_resolve", "service_health_get", "service_task_list", "service_logs_get"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executor := NewExecutor(Dependencies{Spec: config.Spec{Assistant: config.AssistantSpec{Tools: tc.tools}}})
			assert.Equal(t, tc.want, executor.DeploymentGetAllowed())
		})
	}
}
