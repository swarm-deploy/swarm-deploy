package initjob

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/artarts36/specw"
	"github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/registry"
	swarmclient "github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestBuildInitServiceSpecMapsEntrypointAndCommand(t *testing.T) {
	runner := &InitJobRunner{}

	serviceSpec, err := runner.buildInitServiceSpec(context.Background(), InitJobSpec{
		StackName:   "test-stack",
		ServiceName: "api",
		Job: compose.InitJob{
			Name:       "migrate",
			Image:      "ghcr.io/acme/api:1.0.0",
			Entrypoint: []string{"/bin/sh", "-c"},
			Command:    []string{"./bin/migrate up"},
		},
	}, "migrate-test")
	require.NoError(t, err)
	require.NotNil(t, serviceSpec.TaskTemplate.ContainerSpec)

	assert.Equal(t, []string{"/bin/sh", "-c"}, serviceSpec.TaskTemplate.ContainerSpec.Command)
	assert.Equal(t, []string{"./bin/migrate up"}, serviceSpec.TaskTemplate.ContainerSpec.Args)
}

func TestBuildInitServiceSpecMapsCommandToArgsWithoutEntrypoint(t *testing.T) {
	runner := &InitJobRunner{}

	serviceSpec, err := runner.buildInitServiceSpec(context.Background(), InitJobSpec{
		StackName:   "test-stack",
		ServiceName: "api",
		Job: compose.InitJob{
			Name:    "migrate",
			Image:   "ghcr.io/acme/api:1.0.0",
			Command: []string{"./bin/migrate", "up"},
		},
	}, "migrate-test")
	require.NoError(t, err)
	require.NotNil(t, serviceSpec.TaskTemplate.ContainerSpec)

	assert.Empty(t, serviceSpec.TaskTemplate.ContainerSpec.Command)
	assert.Equal(t, []string{"./bin/migrate", "up"}, serviceSpec.TaskTemplate.ContainerSpec.Args)
}

func TestBuildInitServiceSpecUsesReconciledComposeNetworkTargets(t *testing.T) {
	runner := &InitJobRunner{}
	serviceSpec, err := runner.buildInitServiceSpec(context.Background(), InitJobSpec{
		StackName:      "demo",
		ServiceName:    "api",
		DefaultNetwork: []string{"default"},
		NetworkTargets: map[string]string{"default": "network-id"},
		Job:            compose.InitJob{Name: "migrate", Image: "alpine:3"},
	}, "migrate-test")
	require.NoError(t, err)
	assert.Equal(t, []swarm.NetworkAttachmentConfig{{Target: "network-id"}}, serviceSpec.TaskTemplate.Networks)
}

func TestBuildInitServiceSpecUsesResolvedResourceIDs(t *testing.T) {
	runner := &InitJobRunner{swarmService: &swarmclient.Swarm{}}

	spec, err := runner.buildInitServiceSpec(context.Background(), InitJobSpec{
		StackName:   "demo",
		ServiceName: "api",
		ServiceConfigs: []compose.ObjectRef{{
			Source: "app-config",
			Target: "/etc/app/config.yaml",
		}},
		ServiceSecrets: []compose.ObjectRef{{Source: "db-password"}},
		ResolvedConfigs: map[string]resources.ResolvedResource{
			"app-config": {ID: "config-id", Name: "demo_app-config"},
		},
		ResolvedSecrets: map[string]resources.ResolvedResource{
			"db-password": {ID: "secret-id", Name: "demo_db-password"},
		},
		Job: compose.InitJob{Image: "example/migrate:latest"},
	}, "migrate")
	require.NoError(t, err, "build init job spec")

	container := spec.TaskTemplate.ContainerSpec
	require.Len(t, container.Configs, 1, "expected config reference")
	assert.Equal(t, "config-id", container.Configs[0].ConfigID)
	assert.Equal(t, "demo_app-config", container.Configs[0].ConfigName)
	require.Len(t, container.Secrets, 1, "expected secret reference")
	assert.Equal(t, "secret-id", container.Secrets[0].SecretID)
	assert.Equal(t, "demo_db-password", container.Secrets[0].SecretName)
	assert.Equal(t, "/run/secrets/db-password", container.Secrets[0].File.Name)
	assert.Equal(t, "0", container.Secrets[0].File.UID)
	assert.Equal(t, "0", container.Secrets[0].File.GID)
}

func TestBuildInitServiceSpecMountsConfigsLikeService(t *testing.T) {
	parsed, err := compose.Parse([]byte(`services:
  api:
    image: alpine
    secrets: [token, {source: token, target: /etc/token}, {source: cert, target: tls.crt}]
    configs: [app, {source: plain, uid: "1000"}, {source: base, target: /etc/base.conf, mode: 0440}]
    x-init-deploy-jobs:
      - image: migrator
        secrets:
          - {source: token, target: token, uid: "1000", gid: "1001", mode: 0400}
          - {source: cert, target: /run/secrets/tls.crt}
          - key
        configs:
          - {source: app, target: app, uid: "1000", mode: 0400}
          - local
          - {source: owned, uid: "1000", mode: 0400}
          - {source: job, target: /run/secrets/job}
`))
	require.NoError(t, err)
	service := parsed.Services[0]
	resolvedResources := func(names ...string) map[string]resources.ResolvedResource {
		result := map[string]resources.ResolvedResource{}
		for _, name := range names {
			result[name] = resources.ResolvedResource{ID: name + "-id", Name: "demo_" + name}
		}
		return result
	}
	runner := &InitJobRunner{swarmService: &swarmclient.Swarm{}}

	spec, err := runner.buildInitServiceSpec(context.Background(), InitJobSpec{
		StackName: "demo", ServiceName: "api", Job: service.InitJobs[0],
		ServiceSecrets: service.Secrets, ServiceConfigs: service.Configs,
		ResolvedSecrets: resolvedResources("token", "cert", "key"),
		ResolvedConfigs: resolvedResources("app", "plain", "base", "local", "owned", "job"),
	}, "migrate")
	require.NoError(t, err)

	secret := func(name, target string) *swarm.SecretReference {
		return &swarm.SecretReference{SecretID: name + "-id", SecretName: "demo_" + name,
			File: &swarm.SecretReferenceFileTarget{Name: target, UID: "0", GID: "0", Mode: compose.DefaultObjectFileMode}}
	}
	config := func(name, target, uid string, mode os.FileMode) *swarm.ConfigReference {
		return &swarm.ConfigReference{ConfigID: name + "-id", ConfigName: "demo_" + name,
			File: &swarm.ConfigReferenceFileTarget{Name: target, UID: uid, GID: "0", Mode: mode}}
	}
	token := secret("token", "/run/secrets/token")
	token.File.UID, token.File.GID, token.File.Mode = "1000", "1001", 0o400
	assert.Equal(t, []*swarm.SecretReference{
		secret("token", "/etc/token"),
		token,
		secret("cert", "/run/secrets/tls.crt"),
		secret("key", "/run/secrets/key"),
	}, spec.TaskTemplate.ContainerSpec.Secrets, "equivalent targets are mounted once with the job's file settings")
	assert.Equal(t, []*swarm.ConfigReference{
		config("plain", "/plain", "1000", compose.DefaultObjectFileMode),
		config("base", "/etc/base.conf", "0", 0o440),
		config("app", "app", "1000", 0o400),
		config("local", "/local", "0", compose.DefaultObjectFileMode),
		config("owned", "/owned", "1000", 0o400),
		config("job", "/run/secrets/job", "0", compose.DefaultObjectFileMode),
	}, spec.TaskTemplate.ContainerSpec.Configs)
}

func TestInitJobRunnerCollectsLogsWithoutChangingOutcomeAndCleansUp(t *testing.T) {
	for _, testCase := range []struct {
		name          string
		taskState     swarm.TaskState
		taskError     string
		logs          []byte
		logsFailure   bool
		logsTruncated bool
		wantStatus    InitJobStatus
		wantError     bool
		wantAvailable bool
		wantTruncated bool
		wantLogs      []byte
	}{
		{name: "successful execution", taskState: swarm.TaskStateComplete, logs: []byte("migration complete\n"),
			wantStatus: InitJobSucceeded, wantAvailable: true, wantLogs: []byte("migration complete\n")},
		{name: "successful empty output", taskState: swarm.TaskStateComplete, logs: []byte{},
			wantStatus: InitJobSucceeded, wantAvailable: true, wantLogs: []byte{}},
		{name: "failed execution", taskState: swarm.TaskStateFailed, taskError: "exit code 1", logs: []byte("failed\n"),
			wantStatus: InitJobFailed, wantError: true, wantAvailable: true, wantLogs: []byte("failed\n")},
		{name: "logs unavailable after success", taskState: swarm.TaskStateComplete, logsFailure: true,
			wantStatus: InitJobSucceeded, wantAvailable: false},
		{name: "logs unavailable after failure", taskState: swarm.TaskStateFailed, taskError: "exit code 2", logsFailure: true,
			wantStatus: InitJobFailed, wantError: true, wantAvailable: false},
		{name: "truncation reported by manager", taskState: swarm.TaskStateComplete, logs: []byte("last"), logsTruncated: true,
			wantStatus: InitJobSucceeded, wantAvailable: true, wantTruncated: true,
			wantLogs: []byte("last")},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			deleted := make(chan struct{}, 1)
			manager := initJobManager(t, swarmclient.TaskState(testCase.taskState), testCase.taskError, deleted)
			var logErr error
			if testCase.logsFailure {
				logErr = errors.New("logs unavailable")
			}
			manager.EXPECT().LogTail(gomock.Any(), "service-id", initJobLogLimit).Return(testCase.logs, testCase.logsTruncated, logErr)
			runner := newTestInitJobRunner(t, time.Millisecond, time.Second, manager)
			execution, runErr := runner.Run(t.Context(), InitJobSpec{
				StackName: "app", ServiceName: "api",
				Job: compose.InitJob{Name: "migrate", Image: "example/migrate:1"},
			})
			if testCase.wantError {
				require.Error(t, runErr)
			} else {
				require.NoError(t, runErr)
			}
			assert.Equal(t, testCase.wantStatus, execution.Status)
			assert.Equal(t, testCase.wantAvailable, execution.LogsAvailable)
			assert.Equal(t, testCase.wantTruncated, execution.LogsTruncated)
			assert.Equal(t, testCase.wantLogs, execution.Logs)
			select {
			case <-deleted:
			case <-time.After(2 * time.Second):
				t.Fatal("Init Job service cleanup was not called")
			}
		})
	}
}

func TestInitJobRunnerCollectsLogsAfterStageTimeoutWithinParentDeadline(t *testing.T) {
	for _, override := range []bool{false, true} {
		t.Run(fmt.Sprint(override), func(t *testing.T) {
			deleted := make(chan struct{}, 1)
			manager := initJobManager(t, swarmclient.TaskStateRunning, "", deleted)
			manager.EXPECT().LogTail(gomock.Any(), "service-id", initJobLogLimit).Return([]byte("still running\n"), false, nil)
			runner := newTestInitJobRunner(t, 10*time.Millisecond, 100*time.Millisecond, manager)
			job := compose.InitJob{Name: "migrate", Image: "example/migrate:1"}
			if override {
				runner.timeout = time.Hour
				job.Timeout = specw.Duration{Value: 100 * time.Millisecond}
			}

			execution, runErr := runner.Run(t.Context(), InitJobSpec{
				StackName: "app", ServiceName: "api",
				Job: job,
			})
			require.ErrorIs(t, runErr, context.DeadlineExceeded)
			assert.Equal(t, InitJobInterrupted, execution.Status)
			assert.True(t, execution.LogsAvailable)
			assert.Equal(t, []byte("still running\n"), execution.Logs)
			select {
			case <-deleted:
			case <-time.After(2 * time.Second):
				t.Fatal("Init Job service cleanup was not called")
			}
		})
	}
}

func TestInitJobLogStreamCancellationPreventsSuccess(t *testing.T) {
	started := make(chan struct{})
	manager := swarmclient.NewMockServiceManager(gomock.NewController(t))
	manager.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).Return("job-id", nil)
	manager.EXPECT().ListTasks(gomock.Any(), "job-id").Return([]swarmclient.ServiceTask{{
		CurrentState: swarmclient.TaskStateComplete,
	}}, nil)
	manager.EXPECT().LogTail(gomock.Any(), "job-id", initJobLogLimit).
		DoAndReturn(func(ctx context.Context, _ string, _ int) ([]byte, bool, error) {
			close(started)
			<-ctx.Done()
			return nil, false, ctx.Err()
		})
	runner := &InitJobRunner{
		swarmService: &swarmclient.Swarm{Services: manager}, authManager: &registry.NopAuthManager{},
		metrics: &metrics.NopDeploys{}, pollInterval: time.Millisecond, timeout: time.Minute,
		deleteTasks: make(chan initJobDeleteTask, 1),
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	var result Result
	go func() {
		var runErr error
		result, runErr = runner.Run(ctx, Spec{
			StackName: "app", ServiceName: "api", Job: compose.InitJob{Name: "completed", Image: "alpine:3"},
		})
		done <- runErr
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, Interrupted, result.Status)
	case <-time.After(time.Second):
		t.Fatal("Init Job logs ignored parent cancellation")
	}
}

func newTestInitJobRunner(t *testing.T, pollInterval, timeout time.Duration, manager swarmclient.ServiceManager) *InitJobRunner {
	runner := &InitJobRunner{
		swarmService: &swarmclient.Swarm{Services: manager},
		authManager:  &registry.NopAuthManager{}, metrics: &metrics.NopDeploys{},
		pollInterval: pollInterval, timeout: timeout,
		deleteTasks: make(chan initJobDeleteTask, initJobDeleteTasksBuffer),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		runner.RunCleanup(t.Context(), nil)
	}()
	t.Cleanup(func() { <-done })
	return runner
}

func initJobManager(t *testing.T, state swarmclient.TaskState, taskError string, deleted chan<- struct{}) *swarmclient.MockServiceManager {
	t.Helper()
	manager := swarmclient.NewMockServiceManager(gomock.NewController(t))
	manager.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).Return("service-id", nil)
	manager.EXPECT().ListTasks(gomock.Any(), "service-id").Return([]swarmclient.ServiceTask{{CurrentState: state, Error: taskError}}, nil).MinTimes(1)
	manager.EXPECT().Remove(gomock.Any(), "service-id").DoAndReturn(func(context.Context, string) error { deleted <- struct{}{}; return nil })
	return manager
}
