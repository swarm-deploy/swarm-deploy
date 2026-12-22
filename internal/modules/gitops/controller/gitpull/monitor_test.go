package gitpull

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

const (
	repositoryA = "git.example.com/team/a"
	repositoryB = "git.example.com/team/b"
)

func TestTransition(t *testing.T) {
	failure := &Failure{Category: gitx.FailureAuthentication, Description: "Git repository authentication failed"}

	for _, tc := range []struct {
		name        string
		previous    *model.GitPullFailure
		observation Observation
		wantNext    *model.GitPullFailure
		wantEvents  []events.Event
	}{
		{
			name:        "success without previous failure emits no event",
			observation: Observation{Repository: repositoryB, TriggerReason: "poll"},
		},
		{
			name:        "first failure is recorded",
			observation: Observation{Repository: repositoryB, TriggerReason: "poll", Failure: failure},
			wantNext:    &model.GitPullFailure{Repository: repositoryB},
			wantEvents: []events.Event{
				&events.GitPullFailed{
					Repository:    repositoryB,
					Category:      events.GitFailureCategory(gitx.FailureAuthentication),
					Description:   "Git repository authentication failed",
					TriggerReason: "poll",
				},
			},
		},
		{
			name:        "success after failure publishes recovery",
			previous:    &model.GitPullFailure{Repository: repositoryB},
			observation: Observation{Repository: repositoryB, TriggerReason: "webhook"},
			wantEvents: []events.Event{
				&events.GitPullSucceeded{Repository: repositoryB, TriggerReason: "webhook"},
			},
		},
		{
			name:        "repeated failure is published again",
			previous:    &model.GitPullFailure{Repository: repositoryB},
			observation: Observation{Repository: repositoryB, TriggerReason: "poll", Failure: failure},
			wantNext:    &model.GitPullFailure{Repository: repositoryB},
			wantEvents: []events.Event{
				&events.GitPullFailed{
					Repository:    repositoryB,
					Category:      events.GitFailureCategory(gitx.FailureAuthentication),
					Description:   "Git repository authentication failed",
					TriggerReason: "poll",
				},
			},
		},
		{
			name:        "success on changed repository clears failure without recovery",
			previous:    &model.GitPullFailure{Repository: repositoryA},
			observation: Observation{Repository: repositoryB, TriggerReason: "startup"},
			wantEvents: []events.Event{
				&events.ConfigurationChanged{PreviousRepository: repositoryA, Repository: repositoryB},
			},
		},
		{
			name:        "failure on changed repository replaces failure",
			previous:    &model.GitPullFailure{Repository: repositoryA},
			observation: Observation{Repository: repositoryB, TriggerReason: "startup", Failure: failure},
			wantNext:    &model.GitPullFailure{Repository: repositoryB},
			wantEvents: []events.Event{
				&events.ConfigurationChanged{PreviousRepository: repositoryA, Repository: repositoryB},
				&events.GitPullFailed{
					Repository:    repositoryB,
					Category:      events.GitFailureCategory(gitx.FailureAuthentication),
					Description:   "Git repository authentication failed",
					TriggerReason: "startup",
				},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next, pending := transition(tc.previous, tc.observation)

			assert.Equal(t, tc.wantNext, next, "next failure state")
			assert.Equal(t, tc.wantEvents, pending, "events to publish")
		})
	}
}

func TestMonitorObserve(t *testing.T) {
	errOutbox := errors.New("outbox unavailable")
	failure := &Failure{Category: gitx.FailureAuthentication, Description: "Git repository authentication failed"}

	for _, tc := range []struct {
		name        string
		previous    *model.GitPullFailure
		observation Observation
		// publishErrs are returned by consecutive Publish calls; nil entries succeed.
		publishErrs []error
		wantErr     error
		wantState   *model.GitPullFailure
	}{
		{
			name:        "success without previous failure does not publish",
			observation: Observation{Repository: repositoryB, TriggerReason: "poll"},
		},
		{
			name:        "failure is persisted with its event",
			observation: Observation{Repository: repositoryB, TriggerReason: "manual", Failure: failure},
			publishErrs: []error{nil},
			wantState:   &model.GitPullFailure{Repository: repositoryB},
		},
		{
			name:        "failure state rolls back when its event cannot be published",
			observation: Observation{Repository: repositoryB, TriggerReason: "manual", Failure: failure},
			publishErrs: []error{errOutbox},
			wantErr:     errOutbox,
		},
		{
			name:        "recovery clears failure",
			previous:    &model.GitPullFailure{Repository: repositoryB},
			observation: Observation{Repository: repositoryB, TriggerReason: "startup"},
			publishErrs: []error{nil},
		},
		{
			name:        "recovery state rolls back when its event cannot be published",
			previous:    &model.GitPullFailure{Repository: repositoryB},
			observation: Observation{Repository: repositoryB, TriggerReason: "webhook"},
			publishErrs: []error{errOutbox},
			wantErr:     errOutbox,
			wantState:   &model.GitPullFailure{Repository: repositoryB},
		},
		{
			name:        "repository change rolls back when its event cannot be published",
			previous:    &model.GitPullFailure{Repository: repositoryA},
			observation: Observation{Repository: repositoryB, TriggerReason: "startup"},
			publishErrs: []error{errOutbox},
			wantErr:     errOutbox,
			wantState:   &model.GitPullFailure{Repository: repositoryA},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db, store := newSQLState(t)
			require.NoError(t, store.Update(t.Context(), func(state *model.Runtime) {
				state.GitPullFailure = tc.previous
				state.LastPollAt, state.LastPollResult, state.LastPollError = time.Unix(1, 0), "error", "offline"
			}), "seed previous failure")
			before := readState(t, store)

			publisher := dispatcher.NewMockDispatcher(ctrl)
			calls := make([]any, 0, len(tc.publishErrs))
			for _, publishErr := range tc.publishErrs {
				calls = append(calls, publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(publishErr))
			}
			gomock.InOrder(calls...)

			observation := tc.observation
			observation.CompletedAt = time.Unix(2, 0).UTC()
			observation.Result = "no_change"
			diagnostic := ""
			if observation.Failure != nil {
				observation.Result, diagnostic = "error", observation.Failure.Description
			}
			err := NewMonitor(db, store, publisher).Observe(t.Context(), observation)

			want := before
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr, "observe error")
			} else {
				require.NoError(t, err, "observe")
				want.LastPollAt, want.LastPollResult, want.LastPollError = observation.CompletedAt, observation.Result, diagnostic
			}
			want.GitPullFailure = tc.wantState
			assert.Equal(t, want, readState(t, store))
		})
	}
}

func TestMonitorRecoveryStateSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	t.Run("before restart", func(t *testing.T) {
		db, err := storage.OpenSQLite(t.Context(), dir)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, db.Close()) })
		store := modelstore.NewSQLStore(db)
		publisher := dispatcher.NewMockDispatcher(gomock.NewController(t))
		failure := &Failure{Category: gitx.FailureAuthentication, Description: "Git repository authentication failed"}
		publisher.EXPECT().Publish(gomock.Any(), &events.GitPullFailed{
			Repository: repositoryA, TriggerReason: "poll",
			Category: events.GitFailureCategory(failure.Category), Description: failure.Description,
		}).Return(nil).Times(2)
		monitor := NewMonitor(db, store, publisher)
		for i := range 2 {
			require.NoError(t, monitor.Observe(t.Context(), Observation{
				Repository: repositoryA, TriggerReason: "poll", Failure: failure,
				CompletedAt: time.Unix(int64(i)+1, 0).UTC(), Result: "error",
			}))
		}
		assert.Equal(t, &model.GitPullFailure{Repository: repositoryA}, readState(t, store).GitPullFailure)
	})

	t.Run("after restart", func(t *testing.T) {
		db, err := storage.OpenSQLite(t.Context(), dir)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, db.Close()) })
		store := modelstore.NewSQLStore(db)
		publisher := dispatcher.NewMockDispatcher(gomock.NewController(t))
		publisher.EXPECT().Publish(gomock.Any(), &events.GitPullSucceeded{Repository: repositoryA, TriggerReason: "startup"}).
			Return(nil)
		monitor := NewMonitor(db, store, publisher)
		require.NoError(t, monitor.Observe(t.Context(), Observation{
			Repository: repositoryA, TriggerReason: "startup", CompletedAt: time.Unix(3, 0).UTC(), Result: "no_change",
		}))
		require.NoError(t, monitor.Observe(t.Context(), Observation{
			Repository: repositoryA, TriggerReason: "poll", CompletedAt: time.Unix(4, 0).UTC(), Result: "no_change",
		}))
		state := readState(t, store)
		assert.Nil(t, state.GitPullFailure)
		assert.Empty(t, state.LastPollError)
		assert.Equal(t, time.Unix(4, 0).UTC(), state.LastPollAt)
	})
}

func newSQLState(t *testing.T) (storage.Database, *modelstore.SQLStore) {
	t.Helper()
	db := testutil.OpenSQLite(t)
	return db, modelstore.NewSQLStore(db)
}

func readState(t *testing.T, store *modelstore.SQLStore) model.Runtime {
	t.Helper()
	state, err := store.Read(t.Context())
	require.NoError(t, err, "read state")
	return state
}

func TestMonitorPersistsRemoteAccessIndependentlyOfPullFailure(t *testing.T) {
	db, store := newSQLState(t)
	monitor := NewMonitor(db, store, &dispatcher.NopDispatcher{})
	yes, no := true, false
	for _, tc := range []struct {
		name        string
		observation Observation
		want        *model.GitAccess
	}{
		{name: "initial local failure remains unknown", observation: Observation{Repository: repositoryA, Failure: &Failure{Category: gitx.FailureOther}}},
		{name: "first confirmed success", observation: Observation{Repository: repositoryA, Availability: &yes}, want: &model.GitAccess{Repository: repositoryA, Available: true}},
		{name: "local failure preserves success", observation: Observation{Repository: repositoryA, Failure: &Failure{Category: gitx.FailureOther}}, want: &model.GitAccess{Repository: repositoryA, Available: true}},
		{name: "remote failure", observation: Observation{Repository: repositoryA, Availability: &no, Failure: &Failure{Category: gitx.FailureNetwork}}, want: &model.GitAccess{Repository: repositoryA, Available: false}},
		{name: "local failure preserves remote failure", observation: Observation{Repository: repositoryA, Failure: &Failure{Category: gitx.FailureOther}}, want: &model.GitAccess{Repository: repositoryA, Available: false}},
		{name: "new repository without observation", observation: Observation{Repository: repositoryB, Failure: &Failure{Category: gitx.FailureOther}}, want: &model.GitAccess{Repository: repositoryA, Available: false}},
		{name: "new repository confirmed", observation: Observation{Repository: repositoryB, Availability: &yes}, want: &model.GitAccess{Repository: repositoryB, Available: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, monitor.Observe(t.Context(), tc.observation))
			// Read through a new store to verify persistence, not monitor-local state.
			actual := readState(t, modelstore.NewSQLStore(db))
			assert.Equal(t, tc.want, actual.GitAccess)
			clone := actual.Clone()
			if clone.GitAccess != nil {
				clone.GitAccess.Available = !clone.GitAccess.Available
				assert.NotEqual(t, clone.GitAccess.Available, actual.GitAccess.Available)
			}
		})
	}
}

func TestMonitorAccessRollsBackWithFailurePublication(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, store := newSQLState(t)
	yes, no := true, false
	require.NoError(t, NewMonitor(db, store, &dispatcher.NopDispatcher{}).Observe(t.Context(), Observation{Repository: repositoryA, Availability: &yes}))
	publisher := dispatcher.NewMockDispatcher(ctrl)
	publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(errors.New("outbox unavailable"))
	require.Error(t, NewMonitor(db, store, publisher).Observe(t.Context(), Observation{
		Repository: repositoryA, Availability: &no, Failure: &Failure{Category: gitx.FailureNetwork},
	}))
	assert.Equal(t, &model.GitAccess{Repository: repositoryA, Available: true}, readState(t, store).GitAccess)
}
