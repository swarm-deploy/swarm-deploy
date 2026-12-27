package syncrun

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	eventmetrics "github.com/swarm-deploy/swarm-deploy/internal/modules/event/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/controller/gitpull"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"go.uber.org/mock/gomock"
)

const (
	pollBenchmarkRemote   = "https://git.example.com/team/app.git"
	pollBenchmarkRevision = "0123456789abcdef0123456789abcdef01234567"
	pollBenchmarkError    = "Git repository DNS lookup failed"
)

type gitPollScenario struct {
	name         string
	wasAvailable bool
	pullErr      error
	wantEvent    events.TypeName
}

func gitPollScenarios() []gitPollScenario {
	networkErr := &net.DNSError{Err: "temporary DNS failure", Name: "git.example.com", IsTemporary: true}
	return []gitPollScenario{
		{name: "no_change", wasAvailable: true},
		{name: "first_failure", wasAvailable: true, pullErr: networkErr, wantEvent: (&events.GitPullFailed{}).Type().Name()},
		{name: "repeated_failure", pullErr: networkErr, wantEvent: (&events.GitPullFailed{}).Type().Name()},
		{name: "recovery", wantEvent: (&events.GitPullSucceeded{}).Type().Name()},
	}
}

func BenchmarkGitPoll(b *testing.B) {
	logger := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(logger) })

	for _, scenario := range gitPollScenarios() {
		for _, services := range []int{10, 100, 1000} {
			b.Run(fmt.Sprintf("%s/services=%d", scenario.name, services), func(b *testing.B) {
				b.StopTimer()
				fixture := newGitPollFixture(b, services, scenario, b.N, nil)
				for range b.N {
					fixture.resetTransition(b)
					startedAt := time.Now()
					b.StartTimer()
					fixture.runner.Poll(b.Context())
					b.StopTimer()
					fixture.verifyAndClear(b, startedAt)
				}
				b.ReportMetric(float64(fixture.jsonBytes), "runtime-JSON-bytes")
			})
		}
	}
}

// TestGitPollRuntimeSQL counts statements separately so instrumentation is absent from timed polls.
func TestGitPollRuntimeSQL(t *testing.T) {
	for _, scenario := range gitPollScenarios() {
		t.Run(scenario.name, func(t *testing.T) {
			var counter runtimeSQLCounter
			fixture := newGitPollFixture(t, 10, scenario, 1, &counter)
			startedAt := time.Now()
			fixture.runner.Poll(t.Context())
			t.Logf("gitops_runtime per poll: SELECT=%d UPSERT=%d", counter.selects, counter.upserts)
			require.Equal(t, 1, counter.selects, "SELECT count for gitops_runtime")
			require.Equal(t, 1, counter.upserts, "UPSERT count for gitops_runtime")
			fixture.verifyAndClear(t, startedAt)
		})
	}
}

// runtimeSQLCounter instruments only the benchmark store's real database calls.
type runtimeSQLCounter struct {
	storage.Database
	selects int
	upserts int
}

func (c *runtimeSQLCounter) Get(ctx context.Context, dest any, query string, args ...any) error {
	if strings.HasPrefix(query, "SELECT ") && strings.Contains(query, "gitops_runtime") {
		c.selects++
	}
	return c.Database.Get(ctx, dest, query, args...)
}

func (c *runtimeSQLCounter) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if strings.HasPrefix(query, "INSERT ") && strings.Contains(query, "gitops_runtime") &&
		strings.Contains(query, "ON CONFLICT") {
		c.upserts++
	}
	return c.Database.Exec(ctx, query, args...)
}

type gitPollFixture struct {
	db        storage.Database
	store     *modelstore.SQLStore
	runner    *Runner
	scenario  gitPollScenario
	initial   model.Runtime
	jsonBytes int
}

func newGitPollFixture(tb testing.TB, services int, scenario gitPollScenario, polls int, counter *runtimeSQLCounter) gitPollFixture {
	tb.Helper()
	ctx := tb.Context()
	db, err := storage.OpenSQLite(ctx, tb.TempDir())
	require.NoError(tb, err)
	tb.Cleanup(func() { require.NoError(tb, db.Close()) })

	fixture := gitPollFixture{db: db, store: modelstore.NewSQLStore(db), scenario: scenario,
		initial: gitPollRuntime(services, scenario.wasAvailable)}
	require.NoError(tb, fixture.store.Save(ctx, fixture.initial))
	state, err := fixture.store.Read(ctx)
	require.NoError(tb, err)
	var serviceCount int
	for _, stack := range state.Stacks {
		require.Len(tb, stack.Services, 10)
		serviceCount += len(stack.Services)
	}
	require.Equal(tb, services, serviceCount)
	query, args, err := db.Dialect().From("gitops_runtime").Select("payload").Where(goqu.Ex{"id": 1}).Prepared(true).ToSQL()
	require.NoError(tb, err)
	var payload string
	require.NoError(tb, db.Get(ctx, &payload, query, args...))
	fixture.jsonBytes = len(payload)

	var pollStore modelstore.Store = fixture.store
	if counter != nil {
		counter.Database = db
		pollStore = modelstore.NewSQLStore(counter)
	}
	metricGroup := metrics.NewGroup(metrics.CreateGroupParams{Namespace: "git_poll_benchmark"})
	bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
	subscriber := eventmetrics.NewSubscriber(metricGroup.Events)
	for _, event := range []events.Event{&events.GitPullFailed{}, &events.GitPullSucceeded{}} {
		require.NoError(tb, bus.Subscribe(event.Type().Name(), subscriber.Name(), subscriber))
	}
	if scenario.pullErr != nil {
		classified := gitx.ClassifyPullError(scenario.pullErr, pollBenchmarkRemote, "")
		require.Equal(tb, pollBenchmarkError, classified.Error())
		availability := gitx.RemoteAvailability(classified)
		require.NotNil(tb, availability)
		require.False(tb, *availability)
	}
	repo := gitx.NewMockRepository(gomock.NewController(tb))
	repo.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{
		OldRevision: pollBenchmarkRevision, NewRevision: pollBenchmarkRevision,
	}, scenario.pullErr).Times(polls)
	puller := gitpull.NewPuller(repo, gitpull.NewMonitor(db, pollStore, bus), metricGroup.Git,
		config.GitSpec{Repository: pollBenchmarkRemote})
	fixture.runner = New(nil, repo, metricGroup, bus, pollStore, nil, puller, nil, db, config.GitOpsSpec{})
	return fixture
}

func (f gitPollFixture) resetTransition(tb testing.TB) {
	tb.Helper()
	if f.scenario.wasAvailable != (f.scenario.pullErr == nil) {
		require.NoError(tb, f.store.Save(tb.Context(), f.initial))
	}
}

func (f gitPollFixture) verifyAndClear(tb testing.TB, startedAt time.Time) {
	tb.Helper()
	ctx := tb.Context()
	state, err := f.store.Read(ctx)
	require.NoError(tb, err)
	require.False(tb, state.LastPollAt.Before(startedAt))
	repository := gitx.RepositoryIdentifier(pollBenchmarkRemote)
	success := f.scenario.pullErr == nil
	require.Equal(tb, &model.GitAccess{Repository: repository, Available: success}, state.GitAccess)
	if success {
		require.Equal(tb, "no_change", state.LastPollResult)
		require.Empty(tb, state.LastPollError)
		require.Nil(tb, state.GitPullFailure)
	} else {
		require.Equal(tb, "error", state.LastPollResult)
		require.Equal(tb, pollBenchmarkError, state.LastPollError)
		require.Equal(tb, &model.GitPullFailure{Repository: repository}, state.GitPullFailure)
	}

	query, args, err := f.db.Dialect().From("outbox_events").Select("event_type").Prepared(true).ToSQL()
	require.NoError(tb, err)
	var types []events.TypeName
	require.NoError(tb, f.db.Select(ctx, &types, query, args...))
	if f.scenario.wantEvent == "" {
		require.Empty(tb, types)
		return
	}
	require.Equal(tb, []events.TypeName{f.scenario.wantEvent}, types)
	query, args, err = f.db.Dialect().Delete("outbox_events").Prepared(true).ToSQL()
	require.NoError(tb, err)
	_, err = f.db.Exec(ctx, query, args...)
	require.NoError(tb, err)
}

func gitPollRuntime(services int, available bool) model.Runtime {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	repository := gitx.RepositoryIdentifier(pollBenchmarkRemote)
	desired, applied := strings.Repeat("d", 64), strings.Repeat("a", 64)
	state := model.Runtime{
		GitAccess:  &model.GitAccess{Repository: repository, Available: available},
		LastPollAt: at, LastPollResult: "no_change",
		LastSyncAt: at, LastSyncReason: "startup", LastSyncResult: "success", GitRevision: pollBenchmarkRevision,
		Stacks: make(map[string]model.Stack), Networks: map[string]model.Network{
			"frontend": {Driver: "overlay", LastCommit: pollBenchmarkRevision, LastStatus: "success", LastSyncAt: at},
			"backend":  {Driver: "overlay", LastCommit: pollBenchmarkRevision, LastStatus: "success", LastSyncAt: at},
		},
	}
	if !available {
		state.GitPullFailure = &model.GitPullFailure{Repository: repository}
		state.LastPollResult = "error"
		state.LastPollError = pollBenchmarkError
	}
	for i := range services / 10 {
		name := fmt.Sprintf("stack-%03d", i)
		instances := make(map[string]model.Service, 10)
		for j := range 10 {
			service := fmt.Sprintf("service-%02d", j)
			instances[service] = model.Service{
				Image:         "registry.example.com/" + name + "/" + service + ":v1.2.3",
				DesiredDigest: desired, AppliedDigest: applied,
				DesiredCommit: pollBenchmarkRevision, AppliedCommit: pollBenchmarkRevision,
				SyncStatus: model.SyncStatusSynced, SyncAt: at,
			}
		}
		state.Stacks[name] = model.Stack{
			SourceDigest: desired, LastCommit: pollBenchmarkRevision, Status: model.NewStackStatus(instances),
			LastDeployAt: at, StateUpdatedAt: at, Services: instances,
		}
	}
	return state
}
