package handlers

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func stackRequest(t *testing.T, h *handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestGetStackIdentity(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured bool
		catalog    bool
		wantStatus int
	}{
		{"configured without services", true, false, http.StatusOK},
		{"catalog only", false, true, http.StatusOK},
		{"both projections", true, true, http.StatusOK},
		{"unknown", false, false, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testutil.OpenSQLite(t)
			services := servicestore.NewSQLStore(db)
			// Similar names and unnamed services must not establish the requested identity.
			for _, name := range []string{"app-extra", ""} {
				require.NoError(t, services.ReplaceStack(t.Context(), name, []servicedomain.Info{{Name: "foreign"}}))
			}
			if tc.catalog {
				require.NoError(t, services.ReplaceStack(t.Context(), "app", []servicedomain.Info{{Name: "api"}}))
			}
			stacks := []config.StackSpec{}
			if tc.configured {
				stacks = append(stacks, config.StackSpec{Name: "app", ComposeFile: "app.yaml"})
			}
			cfg := newConfigWithStacks(t, stacks)
			state := modelstore.NewMemoryStore()
			require.NoError(t, state.Update(t.Context(), func(runtime *model.Runtime) {
				// Runtime alone is never a configured GitOps identity.
				runtime.Stacks["app"] = model.Stack{
					LastCommit: "abc123", LastError: "diagnostic", SourceDigest: "sha256:test",
					LastDeployAt: time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC),
					Status:       model.StackStatus{Synced: 3, OutOfSynced: 1},
				}
			}))
			h := &handler{stackProvider: cfg, stateStore: state, services: services,
				syncPauses: syncpause.NewService(db, state, cfg, nil)}
			response := stackRequest(t, h, "/api/v1/stacks/app")
			require.Equal(t, tc.wantStatus, response.Code, response.Body.String())
			if tc.wantStatus != http.StatusOK {
				return
			}
			var result map[string]any
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
			require.Len(t, result, 2)
			assert.Equal(t, "app", result["name"])
			assert.NotContains(t, result, "services")
			if !tc.configured {
				assert.Nil(t, result["gitops"])
			} else {
				require.NotNil(t, result["gitops"])
				// The global list keeps its original contract and identical mapping semantics.
				list := stackRequest(t, h, "/api/v1/stacks")
				require.Equal(t, http.StatusOK, list.Code, list.Body.String())
				var global struct {
					Stacks []map[string]any `json:"stacks"`
				}
				require.NoError(t, json.Unmarshal(list.Body.Bytes(), &global))
				require.Len(t, global.Stacks, 1)
				assert.Equal(t, "app", global.Stacks[0]["name"])
				delete(global.Stacks[0], "name")
				assert.Equal(t, global.Stacks[0], result["gitops"])
			}
		})
	}
}

func TestGetStackReadFailures(t *testing.T) {
	for _, stage := range []string{"catalog", "runtime", "pause"} {
		t.Run(stage, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			services := servicestore.NewMockStore(ctrl)
			cfg := newConfigWithStacks(t, nil)
			state := modelstore.NewMemoryStore()
			h := &handler{stackProvider: cfg, stateStore: state, services: services}
			if stage == "catalog" {
				services.EXPECT().StackExists(gomock.Any(), "app").Return(false, assert.AnError)
			} else {
				cfg = newConfigWithStacks(t, []config.StackSpec{{Name: "app", ComposeFile: "app.yaml"}})
				h.stackProvider = cfg
				db := testutil.OpenSQLite(t)
				// Drop the owning table to exercise the real repository's read failure.
				if stage == "runtime" {
					_, err := db.Exec(t.Context(), "DROP TABLE gitops_runtime")
					require.NoError(t, err)
					h.stateStore = modelstore.NewSQLStore(db)
				} else {
					require.NoError(t, db.Close())
					h.syncPauses = syncpause.NewService(db, state, cfg, nil)
				}
			}
			response := stackRequest(t, h, "/api/v1/stacks/app")
			assert.Equal(t, http.StatusInternalServerError, response.Code, response.Body.String())
			assert.Contains(t, response.Body.String(), "error_message")
		})
	}
}

func TestGetStackRejectsEmptyIdentity(t *testing.T) {
	_, err := (&handler{}).GetStack(t.Context(), generated.GetStackParams{})
	var status *statusError
	require.ErrorAs(t, err, &status)
	assert.Equal(t, http.StatusBadRequest, status.StatusCode())
}
