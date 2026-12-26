package gitpull

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"go.uber.org/mock/gomock"
)

func TestPullerPullOnChangedRepository(t *testing.T) {
	for _, tc := range []struct {
		name       string
		pullErr    error
		wantFailed bool
	}{
		{name: "success removes previous failure without recovery"},
		{name: "failure replaces previous failure", pullErr: errors.New("unavailable"), wantFailed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db, store := newSQLState(t)
			require.NoError(t, store.Update(t.Context(), func(state *model.Runtime) {
				state.GitPullFailure = &model.GitPullFailure{Repository: "git.example.com/team/old"}
			}), "seed previous failure")

			repository := gitx.NewMockRepository(ctrl)
			repository.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{NewRevision: "new"}, tc.pullErr)

			publisher := dispatcher.NewMockDispatcher(ctrl)
			calls := []any{
				publisher.EXPECT().Publish(gomock.Any(), gomock.AssignableToTypeOf(&events.ConfigurationChanged{})).DoAndReturn(
					func(_ context.Context, event events.Event) error {
						changed := event.(*events.ConfigurationChanged)
						assert.Equal(t, "git.example.com/team/old", changed.PreviousRepository)
						assert.Equal(t, "git.example.com/team/new", changed.Repository)
						return nil
					},
				),
			}
			if tc.wantFailed {
				calls = append(calls,
					publisher.EXPECT().Publish(gomock.Any(), gomock.AssignableToTypeOf(&events.GitPullFailed{})).DoAndReturn(
						func(_ context.Context, event events.Event) error {
							assert.Equal(t, "git.example.com/team/new", event.(*events.GitPullFailed).Repository)
							return nil
						},
					),
				)
			}
			gomock.InOrder(calls...)

			puller := NewPuller(repository, NewMonitor(db, store, publisher),
				metrics.NewGroup(metrics.CreateGroupParams{Namespace: "test_git_changed_repository_" + fmt.Sprint(tc.wantFailed)}).Git,
				config.GitSpec{Repository: "https://git.example.com/team/new.git"},
			)

			_, err := puller.Pull(t.Context(), "startup")

			failure := readState(t, store).GitPullFailure
			if tc.wantFailed {
				require.Error(t, err, "pull")
				require.NotNil(t, failure, "persisted failure")
				assert.Equal(t, "git.example.com/team/new", failure.Repository)
			} else {
				require.NoError(t, err, "pull")
				assert.Nil(t, failure, "persisted failure")
			}
		})
	}
}

func TestPullerRetriesRepositoryChangeAfterSecondPublicationFails(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	db, store := newSQLState(t)
	require.NoError(t, store.Update(ctx, func(state *model.Runtime) {
		state.GitAccess = &model.GitAccess{Repository: repositoryA, Available: false}
		state.GitPullFailure = &model.GitPullFailure{Repository: repositoryA}
		state.LastPollAt, state.LastPollResult, state.LastPollError = time.Unix(1, 0), "error", "previous failure"
		state.LastSyncAt, state.LastSyncResult, state.LastSyncReason = time.Unix(2, 0), "success", "manual"
		state.GitRevision = "deployed-revision"
		state.Stacks["app"] = model.Stack{LastCommit: state.GitRevision, Services: map[string]model.Service{
			"web": {Image: "registry.example.com/web:1", SyncStatus: model.SyncStatusSynced},
		}}
		state.Networks["frontend"] = model.Network{Driver: "overlay", LastCommit: state.GitRevision}
	}))
	before := readState(t, store)

	const remote = "https://robot:private-token@git.example.com/team/b.git"
	repo := gitx.NewMockRepository(ctrl)
	repo.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{}, &net.DNSError{Name: remote, IsTemporary: true}).Times(2)
	queue := outbox.New(db)
	publish := func(ctx context.Context, event events.Event) error {
		return queue.Publish(ctx, event, []string{"test-git-events"}, time.Now())
	}
	changeEvent := &events.ConfigurationChanged{PreviousRepository: repositoryA, Repository: repositoryB}
	failureEvent := &events.GitPullFailed{
		Repository: repositoryB, Category: events.GitFailureCategory(gitx.FailureNetwork), Code: events.GitFailureCode(gitx.FailureCodeDNS),
		Description: "Git repository DNS lookup failed", TriggerReason: "startup",
	}
	publisher := dispatcher.NewMockDispatcher(ctrl)
	gomock.InOrder(
		publisher.EXPECT().Publish(gomock.Any(), changeEvent).DoAndReturn(publish),
		publisher.EXPECT().Publish(gomock.Any(), failureEvent).DoAndReturn(func(txCtx context.Context, _ events.Event) error {
			pending, err := queue.ListPublications(txCtx, outbox.ListFilter{})
			require.NoError(t, err)
			require.Len(t, pending, 1, "the first publication was written to SQLite")
			assert.Equal(t, changeEvent, pending[0].Envelope.Event)
			return errors.New("second publication failed")
		}),
		publisher.EXPECT().Publish(gomock.Any(), changeEvent).DoAndReturn(publish),
		publisher.EXPECT().Publish(gomock.Any(), failureEvent).DoAndReturn(publish),
	)
	puller := NewPuller(repo, NewMonitor(db, store, publisher),
		metrics.NewGroup(metrics.CreateGroupParams{Namespace: "test_git_repository_change_rollback"}).Git,
		config.GitSpec{Repository: remote})

	_, err := puller.Pull(ctx, "startup")
	require.EqualError(t, err, failureEvent.Description)
	assert.Equal(t, gitx.FailureCodeDNS, gitx.PullFailureCode(err))
	assert.Equal(t, before, readState(t, store))
	pending, err := queue.ListPublications(ctx, outbox.ListFilter{})
	require.NoError(t, err)
	assert.Empty(t, pending)
	deliveries, err := queue.ListDeliveries(ctx, outbox.ListDeliveriesFilter{})
	require.NoError(t, err)
	assert.Empty(t, deliveries)

	_, err = puller.Pull(ctx, "startup")
	require.EqualError(t, err, failureEvent.Description)
	pending, err = queue.ListPublications(ctx, outbox.ListFilter{})
	require.NoError(t, err)
	require.Len(t, pending, 2)
	assert.Equal(t, changeEvent, pending[0].Envelope.Event)
	assert.Equal(t, failureEvent, pending[1].Envelope.Event)
	deliveries, err = queue.ListDeliveries(ctx, outbox.ListDeliveriesFilter{})
	require.NoError(t, err)
	assert.Len(t, deliveries, 2)

	after := readState(t, store)
	assert.True(t, after.LastPollAt.After(before.LastPollAt))
	before.LastPollAt, before.LastPollError = after.LastPollAt, failureEvent.Description
	before.GitAccess = &model.GitAccess{Repository: repositoryB, Available: false}
	before.GitPullFailure = &model.GitPullFailure{Repository: repositoryB}
	assert.Equal(t, before, after)
}

func TestPullerRecoveryPublicationFailureDoesNotChangeSuccessfulPull(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, store := newSQLState(t)
	require.NoError(t, store.Update(t.Context(), func(state *model.Runtime) {
		state.GitPullFailure = &model.GitPullFailure{Repository: "git.example.com/team/app"}
		state.GitAccess = &model.GitAccess{Repository: "git.example.com/team/app", Available: false}
		state.LastPollAt, state.LastPollResult, state.LastPollError = time.Unix(1, 0), "error", "offline"
	}), "seed previous failure")
	before := readState(t, store)

	repository := gitx.NewMockRepository(ctrl)
	repository.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{OldRevision: "one", NewRevision: "two", Updated: true}, nil)
	publisher := dispatcher.NewMockDispatcher(ctrl)
	publisher.EXPECT().Publish(gomock.Any(), gomock.AssignableToTypeOf(&events.GitPullSucceeded{})).
		Return(errors.New("outbox unavailable"))

	puller := NewPuller(repository, NewMonitor(db, store, publisher),
		metrics.NewGroup(metrics.CreateGroupParams{Namespace: "test_git_pull_recovery_publication"}).Git,
		config.GitSpec{Repository: "https://git.example.com/team/app.git"},
	)

	result, err := puller.Pull(t.Context(), "poll")

	require.NoError(t, err, "pull")
	assert.True(t, result.Updated)
	assert.Equal(t, "two", result.NewRevision)
	assert.Equal(t, before, readState(t, store), "failed recovery publication must remain retryable")
}

func TestPullerFailureMonitoringCoversEveryPullTrigger(t *testing.T) {
	for _, reason := range []string{"startup", "poll", "manual", "webhook"} {
		t.Run(reason, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db, store := newSQLState(t)
			repository := gitx.NewMockRepository(ctrl)
			repository.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{},
				errors.New("https://robot:private-token@git.example.com failed"))
			publisher := dispatcher.NewMockDispatcher(ctrl)
			publisher.EXPECT().Publish(gomock.Any(), gomock.AssignableToTypeOf(&events.GitPullFailed{})).DoAndReturn(
				func(_ context.Context, event events.Event) error {
					failed := event.(*events.GitPullFailed)
					assert.Equal(t, reason, failed.TriggerReason)
					assert.Equal(t, "git.example.com/team/app", failed.Repository)
					assert.Equal(t, events.GitFailureCodePullFailed, failed.Code)
					assert.NotContains(t, failed.Description, "private-token")
					return nil
				},
			)

			puller := NewPuller(repository, NewMonitor(db, store, publisher),
				metrics.NewGroup(metrics.CreateGroupParams{Namespace: "test_git_pull_trigger_" + reason}).Git,
				config.GitSpec{Repository: "https://robot:private-token@git.example.com/team/app.git"},
			)

			_, err := puller.Pull(t.Context(), reason)

			require.Error(t, err, "pull")
			assert.NotContains(t, err.Error(), "private-token")
			state := readState(t, store)
			assert.False(t, state.LastPollAt.IsZero())
			assert.Equal(t, "error", state.LastPollResult)
			assert.Equal(t, err.Error(), state.LastPollError)
		})
	}
}

func TestPullerLogsSafeErrorTypesForUnclassifiedFailure(t *testing.T) {
	const secret = "private-token"
	previousLogger := slog.Default()
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })

	db, store := newSQLState(t)
	repository := gitx.NewMockRepository(gomock.NewController(t))
	repository.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{},
		fmt.Errorf("pull failed: %w", errors.New(secret)))
	puller := NewPuller(repository, NewMonitor(db, store, &dispatcher.NopDispatcher{}),
		metrics.NewGroup(metrics.CreateGroupParams{Namespace: "test_git_pull_error_types"}).Git,
		config.GitSpec{Repository: "https://git.example.com/team/app.git"},
	)

	_, err := puller.Pull(t.Context(), "poll")

	require.Error(t, err)
	assert.Contains(t, logs.String(), `"code":"git_pull_failed"`)
	assert.Contains(t, logs.String(), `"error_types":["*fmt.wrapError","*errors.errorString"]`)
	assert.NotContains(t, logs.String(), secret)
}

func TestPullerFailureWithMalformedCredentialURLPublishesSafeIdentifier(t *testing.T) {
	const secret = "private-token"
	for index, remote := range []string{
		"https://robot:" + secret + "%zz@git.example.com/team/app.git",
		"https:robot:" + secret + "@git.example.com/team/app.git",
		"https:robot:" + secret + "%zz@git.example.com/team/app.git",
		"https:/",
	} {
		t.Run(remote, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db, store := newSQLState(t)
			repository := gitx.NewMockRepository(ctrl)
			repository.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{}, errors.New("remote unavailable"))
			publisher := dispatcher.NewMockDispatcher(ctrl)
			publisher.EXPECT().Publish(gomock.Any(), gomock.AssignableToTypeOf(&events.GitPullFailed{})).DoAndReturn(
				func(_ context.Context, event events.Event) error {
					failed := event.(*events.GitPullFailed)
					assert.Regexp(t, `^repository-[0-9a-f]{16}$`, failed.Repository)
					assert.NotContains(t, failed.Repository, secret)
					return nil
				},
			)

			puller := NewPuller(repository, NewMonitor(db, store, publisher),
				metrics.NewGroup(metrics.CreateGroupParams{
					Namespace: fmt.Sprintf("test_git_pull_malformed_remote_%d", index),
				}).Git,
				config.GitSpec{Repository: remote},
			)

			_, err := puller.Pull(t.Context(), "startup")

			require.Error(t, err, "pull")
			assert.NotContains(t, err.Error(), secret)
			failure := readState(t, store).GitPullFailure
			require.NotNil(t, failure, "persisted failure")
			assert.Regexp(t, `^repository-[0-9a-f]{16}$`, failure.Repository)
			assert.NotContains(t, failure.Repository, secret)
		})
	}
}

func TestPullerRecordsRemoteObservation(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name string
		err  error
		want *bool
	}{
		{name: "success", want: &yes},
		{name: "remote failure", err: transport.ErrAuthenticationRequired, want: &no},
		{name: "local failure", err: errors.New("cannot read local HEAD")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, store := newSQLState(t)
			repository := gitx.NewMockRepository(gomock.NewController(t))
			repository.EXPECT().Pull(gomock.Any()).Return(gitx.PullResult{}, tc.err)
			puller := NewPuller(repository, NewMonitor(db, store, &dispatcher.NopDispatcher{}),
				metrics.NewGroup(metrics.CreateGroupParams{Namespace: "test_git_access_" + strings.ReplaceAll(tc.name, " ", "_")}).Git,
				config.GitSpec{Repository: "https://robot:private-token@git.example.com/team/app.git"})
			_, err := puller.Pull(t.Context(), "manual")
			if tc.err != nil {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			state := readState(t, store)
			if tc.want == nil {
				assert.Nil(t, state.GitAccess)
			} else {
				require.NotNil(t, state.GitAccess)
				assert.Equal(t, *tc.want, state.GitAccess.Available)
				assert.Equal(t, "git.example.com/team/app", state.GitAccess.Repository)
			}
		})
	}
}
