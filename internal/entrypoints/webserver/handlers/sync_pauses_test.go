package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	gitopsmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

type pauseStackProvider struct{}

func (pauseStackProvider) Stacks() []config.StackSpec { return []config.StackSpec{{Name: "app"}} }

func TestSyncPauseResponsesValidateAndDoNotDoubleCount(t *testing.T) {
	state := modelstore.NewMemoryStore()
	require.NoError(t, state.Update(t.Context(), func(runtime *gitopsmodel.Runtime) {
		runtime.Stacks["app"] = gitopsmodel.Stack{Services: map[string]gitopsmodel.Service{"api": {}, "worker": {}}}
	}))
	pauses := syncpause.NewService(testutil.OpenSQLite(t), state, pauseStackProvider{}, &dispatcher.NopDispatcher{})
	_, err := pauses.SetStack(t.Context(), "app", nil)
	require.NoError(t, err)
	_, err = pauses.SetService(t.Context(), "app", "api", nil)
	require.NoError(t, err)
	h := &handler{syncPauses: pauses}

	stackResponse, err := h.GetStackSyncPauses(t.Context(), generated.GetStackSyncPausesParams{Stack: "app"})
	require.NoError(t, err)
	stack := stackResponse.(*generated.StackSyncPausesResponse)
	require.NoError(t, stack.Validate())
	assert.Equal(t, 2, stack.EffectivelyPausedServices)
	require.Len(t, stack.EffectiveServices, 2)
	assert.Equal(t, generated.EffectiveSyncPauseSourceBoth, stack.EffectiveServices[0].Source)
	assert.Equal(t, generated.EffectiveSyncPauseSourceStack, stack.EffectiveServices[1].Source)
	require.Len(t, stack.ServicePauses, 1)
	assert.True(t, stack.ServicePauses[0].ExpiresAt.IsNull())

	service, err := h.GetServiceSyncPause(t.Context(), generated.GetServiceSyncPauseParams{Stack: "app", Service: "api"})
	require.NoError(t, err)
	require.NoError(t, service.Validate())
	assert.True(t, service.EffectivePaused)
	source, ok := service.EffectiveSource.Get()
	require.True(t, ok)
	assert.Equal(t, generated.EffectiveSyncPauseSourceBoth, source)
}

func TestSyncPauseErrorsThroughGeneratedClient(t *testing.T) {
	pauses := syncpause.NewService(testutil.OpenSQLite(t), modelstore.NewMemoryStore(), pauseStackProvider{}, &dispatcher.NopDispatcher{})
	h := &handler{syncPauses: pauses}
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)
	api := httptest.NewTestServer(t, server)

	client, err := generated.NewClient("http://swarm.invalid", generated.WithClient(api.Client()))
	require.NoError(t, err)

	// The explicit 404 is a response variant. A default response is returned as an error.
	stack, err := client.GetStackSyncPauses(t.Context(), generated.GetStackSyncPausesParams{Stack: "unknown"})
	require.NoError(t, err)
	failure, ok := stack.(*generated.ErrorResponse)
	require.True(t, ok)
	assert.Equal(t, "stack_not_managed", failure.ErrorCode)
	assert.NotEmpty(t, failure.ErrorMessage)

	_, err = client.GetServiceSyncPause(t.Context(), generated.GetServiceSyncPauseParams{Stack: "app", Service: "unknown"})
	var apiErr *generated.APIErrorStatusCode
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)
	assert.Equal(t, "service_not_managed", apiErr.Response.ErrorCode)
	assert.NotEmpty(t, apiErr.Response.ErrorMessage)
}
