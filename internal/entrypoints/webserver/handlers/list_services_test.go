package handlers

import (
	"encoding/json/v2"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
			path := "/api/v1/services"
			if filtered {
				path += "?stack=app"
				services.EXPECT().ReadByStack(gomock.Any(), "app").Return(items, nil)
			} else {
				items = append(items, servicedomain.Info{Stack: "app-extra", Name: "other"})
				services.EXPECT().ReadAll(gomock.Any()).Return(items, nil)
			}
			state := modelstore.NewMemoryStore()
			require.NoError(t, state.Update(t.Context(), func(runtime *model.Runtime) {
				runtime.Stacks["app"] = model.Stack{LastCommit: "abc123"}
			}))
			h := &handler{services: services, stateStore: state}
			response := stackRequest(t, h, path)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			expected := toGeneratedServiceInfos(items, model.Runtime{Stacks: map[string]model.Stack{"app": {LastCommit: "abc123"}}})
			payload, err := json.Marshal(map[string]any{"services": expected})
			require.NoError(t, err)
			assert.JSONEq(t, string(payload), response.Body.String())
		})
	}
}

func TestListServicesExactFilterAndEmptyResults(t *testing.T) {
	services := servicestore.NewSQLStore(testutil.OpenSQLite(t))
	for _, name := range []string{"app", "app-extra", ""} {
		require.NoError(t, services.ReplaceStack(t.Context(), name, []servicedomain.Info{{Name: "web"}}))
	}
	h := &handler{services: services, stateStore: modelstore.NewMemoryStore()}
	response := stackRequest(t, h, "/api/v1/services?stack=app")
	require.Equal(t, http.StatusOK, response.Code)
	var result struct {
		Services []servicedomain.Info `json:"services"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	require.Len(t, result.Services, 1)
	assert.Equal(t, "app", result.Services[0].Stack)
	response = stackRequest(t, h, "/api/v1/services?stack=missing")
	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"services":[]}`, response.Body.String())
	response = stackRequest(t, h, "/api/v1/services?stack=")
	assert.Equal(t, http.StatusBadRequest, response.Code)
}

func TestListServicesReadFailures(t *testing.T) {
	for _, stage := range []string{"all", "scoped", "runtime"} {
		t.Run(stage, func(t *testing.T) {
			services := servicestore.NewMockStore(gomock.NewController(t))
			h := &handler{services: services, stateStore: modelstore.NewMemoryStore()}
			path := "/api/v1/services"
			switch stage {
			case "all":
				services.EXPECT().ReadAll(gomock.Any()).Return(nil, assert.AnError)
			case "scoped":
				path += "?stack=app"
				services.EXPECT().ReadByStack(gomock.Any(), "app").Return(nil, assert.AnError)
			case "runtime":
				db := testutil.OpenSQLite(t)
				_, err := db.Exec(t.Context(), "DROP TABLE gitops_runtime")
				require.NoError(t, err)
				h.stateStore = modelstore.NewSQLStore(db)
			}
			response := stackRequest(t, h, path)
			assert.Equal(t, http.StatusInternalServerError, response.Code, response.Body.String())
		})
	}
}
