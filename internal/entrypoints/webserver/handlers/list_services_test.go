package handlers

import (
	"encoding/json/v2"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestListServicesUsesScopedRepositoryRead(t *testing.T) {
	for _, filtered := range []bool{false, true} {
		t.Run(map[bool]string{false: "unfiltered", true: "filtered"}[filtered], func(t *testing.T) {
			ctrl := gomock.NewController(t)
			services := servicestore.NewMockStore(ctrl)
			items := []servicedomain.Info{{Stack: "app", Name: "api", Image: "nginx:1"}}
			var params generated.ListServicesParams
			if filtered {
				params.Stack = generated.NewOptString("app")
				services.EXPECT().List(gomock.Any(), servicedomain.ListFilter{Stacks: []string{"app"}}).Return(items, nil)
			} else {
				items = append(items, servicedomain.Info{Stack: "app-extra", Name: "other"})
				services.EXPECT().List(gomock.Any(), servicedomain.ListFilter{}).Return(items, nil)
			}
			state := modelstore.NewMemoryStore()
			require.NoError(t, state.Update(t.Context(), func(runtime *model.Runtime) {
				runtime.Stacks["app"] = model.Stack{LastCommit: "abc123"}
			}))
			h := &handler{services: services, stateStore: state}
			response, err := h.ListServices(t.Context(), params)
			require.NoError(t, err)
			require.Len(t, response.Services, len(items))
			for i, item := range items {
				assert.Equal(t, item.Stack, response.Services[i].Stack)
				assert.Equal(t, item.Name, response.Services[i].Name)
			}
			assert.Equal(t, "nginx:1", response.Services[0].Image)
		})
	}
}

func TestListServicesExactFilterAndEmptyResults(t *testing.T) {
	services := servicestore.NewSQLStore(testutil.OpenSQLite(t))
	for _, name := range []string{"app", "app-extra", ""} {
		require.NoError(t, services.ReplaceStack(t.Context(), name, []servicedomain.Info{{Name: "web"}}))
	}
	h := &handler{services: services, stateStore: modelstore.NewMemoryStore()}
	result, err := h.ListServices(t.Context(), generated.ListServicesParams{Stack: generated.NewOptString("app")})
	require.NoError(t, err)
	require.Len(t, result.Services, 1)
	assert.Equal(t, "app", result.Services[0].Stack)
	result, err = h.ListServices(t.Context(), generated.ListServicesParams{Stack: generated.NewOptString("missing")})
	require.NoError(t, err)
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	assert.JSONEq(t, `{"services":[]}`, string(encoded))
}

func TestListServicesReadFailures(t *testing.T) {
	for _, stage := range []string{"all", "scoped", "runtime"} {
		t.Run(stage, func(t *testing.T) {
			services := servicestore.NewMockStore(gomock.NewController(t))
			h := &handler{services: services, stateStore: modelstore.NewMemoryStore()}
			var params generated.ListServicesParams
			switch stage {
			case "all":
				services.EXPECT().List(gomock.Any(), servicedomain.ListFilter{}).Return(nil, assert.AnError)
			case "scoped":
				params.Stack = generated.NewOptString("app")
				services.EXPECT().List(gomock.Any(), servicedomain.ListFilter{Stacks: []string{"app"}}).Return(nil, assert.AnError)
			case "runtime":
				db := testutil.OpenSQLite(t)
				_, err := db.Exec(t.Context(), "DROP TABLE gitops_runtime")
				require.NoError(t, err)
				h.stateStore = modelstore.NewSQLStore(db)
			}
			_, err := h.ListServices(t.Context(), params)
			require.Error(t, err)
			assert.Equal(t, http.StatusInternalServerError, h.NewError(t.Context(), err).StatusCode)
		})
	}
}
