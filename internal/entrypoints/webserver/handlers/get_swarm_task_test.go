package handlers

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	clusterrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/infrastructure/repository"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestTaskEnvironmentLiterals(t *testing.T) {
	t.Parallel()

	entries := []string{
		"DB_PASSWORD=synthetic-secret",
		"PUBLIC_URL=https://user:synthetic-secret@example.test/path",
		"APP_ENV=production",
		"EMPTY=",
		"VALUE=left=middle=right",
		"UNICODE=Привет 🌍",
		"API_TOKEN=секрет🌍",
		"MALFORMED",
	}

	h := &handler{}
	mapped := h.taskEnvironment(t.Context(), swarm.ServiceTaskDetails{Environment: entries})
	require.Len(t, mapped, len(entries))

	assert.True(t, mapped[0].Encoded, "sensitive variable name must be detected")
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("synthetic-secret")), mapped[0].Value)
	decoded, err := base64.StdEncoding.DecodeString(mapped[0].Value)
	require.NoError(t, err)
	assert.Equal(t, "synthetic-secret", string(decoded))

	assert.True(t, mapped[1].Encoded, "sensitive variable value must be detected")
	decoded, err = base64.StdEncoding.DecodeString(mapped[1].Value)
	require.NoError(t, err)
	assert.Equal(t, "https://user:synthetic-secret@example.test/path", string(decoded))

	assert.Equal(t, generated.EnvironmentVariable{Name: "APP_ENV", Value: "production", Encoded: false}, mapped[2])
	assert.Equal(t, generated.EnvironmentVariable{Name: "EMPTY", Value: "", Encoded: false}, mapped[3])
	assert.Equal(t, generated.EnvironmentVariable{Name: "VALUE", Value: "left=middle=right", Encoded: false}, mapped[4])
	assert.Equal(t, generated.EnvironmentVariable{Name: "UNICODE", Value: "Привет 🌍", Encoded: false}, mapped[5])
	assert.True(t, mapped[6].Encoded)
	decoded, err = base64.StdEncoding.DecodeString(mapped[6].Value)
	require.NoError(t, err)
	assert.Equal(t, "секрет🌍", string(decoded))
	assert.Equal(t, generated.EnvironmentVariable{Name: "MALFORMED", Value: "", Encoded: false}, mapped[7])
	empty := h.taskEnvironment(t.Context(), swarm.ServiceTaskDetails{})
	assert.NotNil(t, empty)
	assert.Empty(t, empty)
}

func TestHandlerGetSwarmTask(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	serviceInspector := swarm.NewMockServiceManager(ctrl)
	h := &handler{serviceInspector: serviceInspector}
	exitCode := 0
	serviceInspector.EXPECT().
		GetTask(gomock.Any(), "task-1").
		Return(swarm.ServiceTaskDetails{
			ID:           "task-1",
			ServiceID:    "service-1",
			NodeID:       "node-1",
			Slot:         1,
			DesiredState: swarm.TaskStateRunning,
			CurrentState: swarm.TaskStateRunning,
			CreatedAt:    time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC),
			UpdatedAt:    time.Date(2026, time.October, 28, 12, 1, 0, 0, time.UTC),
			ContainerID:  "container-1",
			ExitCode:     &exitCode,
			Image:        "api:v2",
			Environment:  []string{"DB_PASSWORD=synthetic-secret", "LOG_LEVEL=debug"},
			Reservations: &swarm.TaskResources{NanoCPUs: 100, MemoryBytes: 200},
			Limits:       &swarm.TaskResources{NanoCPUs: 300, MemoryBytes: 400},
		}, nil)

	result, err := h.GetSwarmTask(t.Context(), generated.GetSwarmTaskParams{TaskID: "task-1"})
	require.NoError(t, err)
	assert.Equal(t, "no-store", result.CacheControl)
	response := result.Response
	encoded, err := json.Marshal(&response)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "synthetic-secret")
	require.Len(t, response.Environment, 2)
	assert.True(t, response.Environment[0].Encoded)
	assert.False(t, response.Environment[1].Encoded)
	assert.Equal(t, "debug", response.Environment[1].Value)
	assert.Equal(t, "api:v2", response.Image)
	assert.Equal(t, int64(0), response.ExitCode.Value)
	reservations, ok := response.Reservations.Get()
	require.True(t, ok)
	assert.Equal(t, int64(100), reservations.NanoCpus)
}

func TestHandlerGetSwarmTaskNotFound(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	serviceInspector := swarm.NewMockServiceManager(ctrl)
	h := &handler{serviceInspector: serviceInspector}
	serviceInspector.EXPECT().GetTask(gomock.Any(), "missing").Return(swarm.ServiceTaskDetails{}, swarm.ErrTaskNotFound)

	_, err := h.GetSwarmTask(context.Background(), generated.GetSwarmTaskParams{TaskID: "missing"})
	require.Error(t, err)
	var statusErr *statusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusNotFound, statusErr.StatusCode())
}

func TestGetSwarmTaskExpandsFromSnapshots(t *testing.T) {
	t.Parallel()
	db := testutil.OpenSQLite(t)
	nodes := clusterrepository.NewNodeRepository(db)
	require.NoError(t, nodes.ReplaceSnapshot(t.Context(), []clusterdomain.Node{
		{ID: "worker", Hostname: "worker-1", PlatformOS: "linux", PlatformArchitecture: "arm64"},
	}))
	services := servicestore.NewSQLStore(db)
	require.NoError(t, services.ReplaceStack(t.Context(), "prod", []servicedomain.Info{
		{DockerID: "svc-old", Name: "old", FullName: "prod_old"},
		{DockerID: "svc", Name: "api", FullName: "prod_api",
			Spec: swarm.ServiceSpec{Labels: map[string]string{"app.zone": "east", "empty": "", "url": "https://user:test@example.test"}}},
	}))

	inspector := swarm.NewMockServiceManager(gomock.NewController(t))
	h := &handler{serviceInspector: inspector, services: services, nodes: nodes}
	inspector.EXPECT().GetTask(gomock.Any(), "t1").Return(swarm.ServiceTaskDetails{
		ID: "t1", ServiceID: "svc", NodeID: "worker", Slot: 2,
		Environment: []string{
			"INSTANCE={{.Task.Name}}@{{.Node.Hostname}}",
			"IDS={{join \"/\" .Service.ID .Node.ID .Task.ID}}",
			"RUNTIME={{ .Service.Name }}-{{.Task.Slot}}={{.Node.Platform.OS}}/{{.Node.Platform.Architecture}}",
			`ZONE={{index .Service.Labels "app.zone"}}`,
			`EMPTY={{index .Service.Labels "empty"}}`,
			`MISSING={{.Task.ID}}:{{index .Service.Labels "missing"}}`,
			"PASSWORD=private-{{.Task.Slot}}",
			"PLAIN=literal",
			`LINK={{index .Service.Labels "url"}}`,
		},
	}, nil)
	got, err := h.GetSwarmTask(t.Context(), generated.GetSwarmTaskParams{TaskID: "t1"})
	require.NoError(t, err)
	env := got.Response.Environment
	require.Len(t, env, 9)
	assert.Equal(t, "{{.Task.Name}}@{{.Node.Hostname}}", env[0].Value)
	for i, want := range []string{"prod_api.2.t1@worker-1", "svc/worker/t1", "prod_api-2=linux/arm64", "east", ""} {
		assert.Equal(t, generated.NewOptString(want), env[i].ResolvedValue, env[i].Name)
	}
	assert.False(t, env[5].ResolvedValue.Set)
	assert.True(t, env[6].Encoded)
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("private-{{.Task.Slot}}")), env[6].Value)
	assert.Equal(t, generated.NewOptString(base64.StdEncoding.EncodeToString([]byte("private-2"))), env[6].ResolvedValue)
	assert.False(t, env[7].ResolvedValue.Set)
	assert.False(t, env[8].Encoded, "only the original variable determines encoding")
	assert.Equal(t, generated.NewOptString("https://user:test@example.test"), env[8].ResolvedValue)
	data, err := json.Marshal(&got.Response)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "private-")
	assert.Contains(t, string(data), `"resolved_value":""`)
}

func TestTaskEnvironmentUsesOnlyRequiredMetadata(t *testing.T) {
	t.Parallel()
	services := servicestore.NewMockStore(gomock.NewController(t))
	h := handler{services: services}
	services.EXPECT().FindByDockerID(gomock.Any(), "svc").Return(servicedomain.Info{FullName: "infra_agent"}, true, nil)
	task := swarm.ServiceTaskDetails{
		ID: "t", ServiceID: "svc", NodeID: "n",
		Environment: []string{"NAME={{.Task.Name}}", "SLOT={{.Task.Slot}}", "SVC={{.Service.Name}}"},
	}
	env := h.taskEnvironment(t.Context(), task)
	require.Len(t, env, 3)
	assert.Equal(t, generated.NewOptString("infra_agent.n.t"), env[0].ResolvedValue)
	assert.Equal(t, generated.NewOptString("n"), env[1].ResolvedValue)
	assert.Equal(t, generated.NewOptString("infra_agent"), env[2].ResolvedValue)

	task.Name = "explicit"
	task.Environment = []string{"NAME={{.Task.Name}}", "ID={{.Service.ID}}"}
	env = h.taskEnvironment(t.Context(), task)
	assert.Equal(t, generated.NewOptString("explicit"), env[0].ResolvedValue)
	assert.Equal(t, generated.NewOptString("svc"), env[1].ResolvedValue)
}

func TestTaskEnvironmentKeepsIncompleteValuesIntact(t *testing.T) {
	t.Parallel()
	services := servicestore.NewMockStore(gomock.NewController(t))
	services.EXPECT().FindByDockerID(gomock.Any(), "old").Return(servicedomain.Info{}, false, nil)
	h := handler{services: services, nodes: clusterrepository.NewNodeRepository(testutil.OpenSQLite(t))}
	values := []string{
		"{{.Task.ID}}-{{.Node.Hostname}}", "{{.Task.Name}}", "{{.Service.Name}}.{{.Task.ID}}",
		"{{.Node.Platform.OS}}", "{{.Task.ID}}-{{.Unknown}}", "{{.Task.ID", "{{.Node.Hostname}}={{.Task.ID}}",
	}
	task := swarm.ServiceTaskDetails{ID: "t", ServiceID: "old", NodeID: "gone", Slot: 1}
	for i, value := range values {
		task.Environment = append(task.Environment, fmt.Sprintf("VAR%d=%s", i, value))
	}
	task.Environment = append(task.Environment, "ID={{.Task.ID}}")
	env := h.taskEnvironment(t.Context(), task)
	require.Len(t, env, len(values)+1)
	for i, value := range values {
		assert.Equal(t, value, env[i].Value)
		assert.False(t, env[i].ResolvedValue.Set, value)
	}
	assert.Equal(t, generated.NewOptString("t"), env[len(values)].ResolvedValue)

	pending := swarm.ServiceTaskDetails{ID: "t", Environment: []string{"PENDING={{.Task.Slot}}", "NODE={{.Node.ID}}"}}
	for _, entry := range h.taskEnvironment(t.Context(), pending) {
		assert.False(t, entry.ResolvedValue.Set)
	}
}

func TestTaskEnvironmentReadErrorOnlyAffectsDependentValues(t *testing.T) {
	t.Parallel()
	services := servicestore.NewMockStore(gomock.NewController(t))
	services.EXPECT().FindByDockerID(gomock.Any(), "svc").Return(servicedomain.Info{}, false, errors.New("unavailable"))
	h := handler{services: services}
	env := h.taskEnvironment(t.Context(), swarm.ServiceTaskDetails{
		ID: "t", ServiceID: "svc", Slot: 2,
		Environment: []string{"ONE={{.Task.Name}}", "TWO={{.Service.Name}}", "THREE={{.Service.ID}}"},
	})
	require.Len(t, env, 3)
	assert.False(t, env[0].ResolvedValue.Set)
	assert.False(t, env[1].ResolvedValue.Set)
	assert.Equal(t, generated.NewOptString("svc"), env[2].ResolvedValue)
}
