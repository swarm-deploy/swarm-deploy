package handlers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/history"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/deletion"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"go.uber.org/mock/gomock"
)

func TestDeletionHTTPWithoutCatalogServices(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db := testutil.OpenSQLite(t)
	cfg := &config.Config{Spec: config.Spec{GitOps: config.GitOpsSpec{Stacks: config.StacksSourceSpec{File: "stacks.yaml"}, Git: config.GitSpec{Repository: dir, Branch: "main"}}}}
	store := modelstore.NewSQLStore(db)
	bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
	hist, err := history.NewSQLStore(db, 10)
	require.NoError(t, err)
	require.NoError(t, bus.Subscribe(events.TypeNameStackUnmanaged, "history", hist))
	pauses := syncpause.NewService(db, store, cfg, bus)
	ctrl := gomock.NewController(t)
	services := swarm.NewMockServiceManager(ctrl)
	configs := swarm.NewMockConfigManager(ctrl)
	secrets := swarm.NewMockSecretManager(ctrl)
	networks := swarm.NewMockNetworkManager(ctrl)
	services.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	configs.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	secrets.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	networks.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	flow := deletion.New(cfg, db, cfg, store, deploymentstore.NewStore(db), pauses, bus, &swarm.Swarm{
		Services: services, Configs: configs, Secrets: secrets, Networks: networks,
	}, git.NewMockRepository(ctrl))
	flow.BindQueue(func(string) bool { return false })
	for _, content := range []string{"- {name: app, composeFile: app.yaml}", "stacks: []"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte(content), 0600))
		flow.BeginReload()
		_, err := cfg.ReloadWithStackCommit(func(stacks []config.StackSpec) error {
			_, commitErr := flow.CommitStacks(ctx, stacks, "revision")
			return commitErr
		}, dir)
		require.NoError(t, err)
		flow.Activate("revision")
	}
	catalog := servicestore.NewSQLStore(db)
	h := &handler{stackProvider: cfg, stateStore: store, syncPauses: pauses, services: catalog, deletions: usecase.NewStackDeletion(flow, nil, catalog)}
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)
	rows, err := flow.List(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	id := rows[0].ID
	call := func(method, path, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/stacks"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	for _, path := range []string{"", "/app"} {
		require.Contains(t, call(http.MethodGet, path, "", 200), id)
	}
	path := "/app/deletion/" + id
	body := call(http.MethodGet, path, "", 200)
	require.Contains(t, body, `"resources":[]`)
	call(http.MethodPost, path, `{"action":"confirm","fingerprint":"obsolete"}`, 409)
	p, err := flow.Review(ctx, "app", id)
	require.NoError(t, err)
	data := `{"action":"orphan","fingerprint":"` + p.Fingerprint + `"}`
	call(http.MethodPost, path, data, 200)
	call(http.MethodPost, path, data, 409)
	call(http.MethodGet, path, "", 409)

	handled, err := bus.ProcessNext(ctx)
	require.NoError(t, err)
	require.True(t, handled)
	entries, err := hist.Read(ctx)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.NotContains(t, entries[0].Details, "username")
	assert.NotContains(t, entries[0].Details, "actor")
}
