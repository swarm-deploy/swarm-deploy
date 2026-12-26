package subscriber

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/codec"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	releasemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement/domain"
	releasestore "github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

func TestSubscriberProjectsOnlyDurableEventTargets(t *testing.T) {
	db := testutil.OpenSQLite(t)
	lifecycle := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})
	desired := compose.File{
		Path: "compose.yaml", Digest: "source",
		Compose: compose.Compose{Services: compose.Services{
			{Name: "api", Image: "example/api:1"},
			{Name: "worker", Image: "example/worker:1"},
			{Name: "admin", Image: "example/admin:1"},
		}},
		Releases: map[string]compose.ReleaseDescriptor{
			"api":    {Source: "github", ExternalID: "org/api@1", Revision: "abc1234", Author: "alice", Body: "api changes"},
			"worker": {Source: "github", ExternalID: "org/worker@1", Author: "bob", Body: "worker changes"},
			"admin":  {Source: "github", ExternalID: "org/admin@1", Author: "carol", Body: "not targeted"},
		},
	}
	attempt, err := lifecycle.StartIfChanged(
		t.Context(), "prod", "commit", desired, true,
		deploymentcontroller.StartOptions{TargetServices: []string{"api", "worker"}},
	)
	require.NoError(t, err)
	require.NotNil(t, attempt)

	original := &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: attempt.DeploymentID, AttemptID: attempt.ID, StackName: "prod",
		Services: []compose.Service{
			{Name: "api", Image: "example/api:1"},
			{Name: "worker", Image: "example/worker:1"},
		},
		StackDefinition: desired,
	}}
	payload, err := codec.Encode(original)
	require.NoError(t, err)
	decoded, err := codec.Decode(events.TypeNameDeploySuccess, codec.Version, payload)
	require.NoError(t, err)
	durable := decoded.(*events.DeploySuccess)
	assert.Empty(t, durable.StackDefinition.Compose.Services, "durable codec intentionally omits Compose definitions")

	releases := releasestore.NewSQLStore(db)
	subscriber := NewSubscriber(deploymentstore.NewStore(db), releases)
	envelope := events.Envelope{ID: "event-1", OccurredAt: time.Now().UTC(), Event: durable}
	require.NoError(t, subscriber.Handle(t.Context(), envelope))
	require.NoError(t, subscriber.Handle(t.Context(), envelope), "repeat delivery is idempotent")

	page, err := releases.List(t.Context(), releasemodel.ListFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, page.Releases, 2)
	serviceNames := make([]string, 0, len(page.Releases))
	for _, release := range page.Releases {
		serviceNames = append(serviceNames, release.ServiceName)
		assert.Equal(t, desired.Releases[release.ServiceName].Revision, release.Revision)
		assert.Equal(t, []string{attempt.DeploymentID}, mustReleaseDeploymentIDs(t, releases, release.ID))
	}
	assert.ElementsMatch(t, []string{"api", "worker"}, serviceNames)
	linked, err := releases.ByDeployment(t.Context(), attempt.DeploymentID)
	require.NoError(t, err)
	require.Len(t, linked, 2)
	assert.ElementsMatch(t, []string{"abc1234", ""}, []string{linked[0].Revision, linked[1].Revision})
}

func TestSubscriberProjectsEveryTerminalDeploymentLifecycleEvent(t *testing.T) {
	tests := []struct {
		name      string
		eventType events.TypeName
		event     func(events.DeployEvent) events.Event
	}{
		{name: "success", eventType: events.TypeNameDeploySuccess,
			event: func(deploy events.DeployEvent) events.Event { return &events.DeploySuccess{DeployEvent: deploy} }},
		{name: "failed", eventType: events.TypeNameDeployFailed,
			event: func(deploy events.DeployEvent) events.Event { return &events.DeployFailed{DeployEvent: deploy} }},
		{name: "interrupted", eventType: events.TypeNameDeployInterrupted,
			event: func(deploy events.DeployEvent) events.Event {
				return &events.DeployInterrupted{
					DeploymentID: deploy.DeploymentID, AttemptID: deploy.AttemptID,
					StackName: deploy.StackName, Commit: deploy.Commit, Services: deploy.Services,
				}
			}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := testutil.OpenSQLite(t)
			lifecycle := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})
			desired := compose.File{
				Path: "compose.yaml", Digest: "source",
				Compose: compose.Compose{Services: compose.Services{{Name: "api", Image: "example/api:1"}}},
				Releases: map[string]compose.ReleaseDescriptor{"api": {
					Source: "github", ExternalID: "org/api@1", Author: "alice", Body: "api changes",
				}},
			}
			attempt, err := lifecycle.StartIfChanged(
				t.Context(), "prod", "commit", desired, true,
				deploymentcontroller.StartOptions{TargetServices: []string{"api"}},
			)
			require.NoError(t, err)

			event := test.event(events.DeployEvent{
				DeploymentID: attempt.DeploymentID, AttemptID: attempt.ID, StackName: "prod", Commit: "commit",
				Services: []compose.Service{{Name: "api", Image: "example/api:1"}}, StackDefinition: desired,
			})
			payload, err := codec.Encode(event)
			require.NoError(t, err)
			durable, err := codec.Decode(test.eventType, codec.Version, payload)
			require.NoError(t, err)

			releases := releasestore.NewSQLStore(db)
			require.NoError(t, NewSubscriber(deploymentstore.NewStore(db), releases).Handle(
				t.Context(), events.Envelope{ID: "event-1", OccurredAt: time.Now().UTC(), Event: durable},
			))
			page, err := releases.List(t.Context(), releasemodel.ListFilter{Limit: 10})
			require.NoError(t, err)
			require.Len(t, page.Releases, 1)
			assert.Equal(t, "api", page.Releases[0].ServiceName)
		})
	}
}

func TestSubscriberRollsBackAllTargetsAndRetriesDurableDelivery(t *testing.T) {
	db := testutil.OpenSQLite(t)
	lifecycle := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})
	desired := compose.File{
		Path: "compose.yaml", Digest: "source",
		Compose: compose.Compose{Services: compose.Services{
			{Name: "api", Image: "example/api:1"},
			{Name: "worker", Image: "example/worker:1"},
		}},
		Releases: map[string]compose.ReleaseDescriptor{
			"api":    {Source: "github", ExternalID: "org/api@1", Author: "alice", Body: "api changes"},
			"worker": {Source: "github", ExternalID: "org/worker@1", Author: "bob", Body: "worker changes"},
		},
	}
	attempt, err := lifecycle.StartIfChanged(
		t.Context(), "prod", "commit", desired, true,
		deploymentcontroller.StartOptions{TargetServices: []string{"api", "worker"}},
	)
	require.NoError(t, err)

	releases := releasestore.NewSQLStore(db)
	bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
	require.NoError(t, bus.Subscribe(events.TypeNameDeploySuccess, "release-replay-test",
		NewSubscriber(deploymentstore.NewStore(db), releases)))
	_, err = db.Exec(t.Context(), `CREATE TRIGGER reject_worker_release BEFORE INSERT ON releases
		WHEN NEW.service_name='worker' BEGIN SELECT RAISE(ABORT, 'reject worker'); END`)
	require.NoError(t, err)
	event := &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: attempt.DeploymentID, AttemptID: attempt.ID, StackName: "prod", Commit: "commit",
		Services: []compose.Service{
			{Name: "api", Image: "example/api:1"},
			{Name: "worker", Image: "example/worker:1"},
		},
		StackDefinition: desired,
	}}
	require.NoError(t, bus.Publish(t.Context(), event))
	handled, err := bus.ProcessNext(t.Context())
	require.NoError(t, err)
	require.True(t, handled)
	assertProjectionCounts(t, db, 0, 0, "failed delivery must roll back every target projection")

	_, err = db.Exec(t.Context(), "DROP TRIGGER reject_worker_release")
	require.NoError(t, err)
	_, err = db.Exec(t.Context(), "UPDATE outbox_deliveries SET available_at=0")
	require.NoError(t, err)
	handled, err = bus.ProcessNext(t.Context())
	require.NoError(t, err)
	require.True(t, handled)
	assertProjectionCounts(t, db, 2, 2, "durable retry must persist both targets")

	// A later Attempt of the same Deployment emits another event but must reuse both links.
	event.AttemptID = "attempt-2"
	require.NoError(t, bus.Publish(t.Context(), event))
	handled, err = bus.ProcessNext(t.Context())
	require.NoError(t, err)
	require.True(t, handled)
	assertProjectionCounts(t, db, 2, 2, "another Attempt must not create duplicates")
}

func TestSubscriberSkipsEventsWithoutDeploymentOrTargets(t *testing.T) {
	db := testutil.OpenSQLite(t)
	releases := releasestore.NewSQLStore(db)
	subscriber := NewSubscriber(deploymentstore.NewStore(db), releases)
	for _, event := range []events.Event{
		&events.DeploySuccess{DeployEvent: events.DeployEvent{StackName: "prod", Services: []compose.Service{{Name: "api"}}}},
		&events.DeployFailed{DeployEvent: events.DeployEvent{DeploymentID: "deployment", StackName: "prod"}},
		&events.DeployInterrupted{DeploymentID: "deployment", StackName: "prod"},
		&events.DeployPreparationFailed{StackName: "prod"},
	} {
		require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{Event: event}))
	}
	page, err := releases.List(t.Context(), releasemodel.ListFilter{Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, page.Releases)
}

func mustReleaseDeploymentIDs(t *testing.T, store *releasestore.SQLStore, releaseID string) []string {
	t.Helper()
	ids, err := store.DeploymentIDs(t.Context(), releaseID, 0)
	require.NoError(t, err)
	return ids
}

func assertProjectionCounts(t *testing.T, db storage.Database, releases, links int, message string) {
	t.Helper()
	var count int
	require.NoError(t, db.Get(t.Context(), &count, "SELECT count(*) FROM releases"))
	assert.Equal(t, releases, count, message)
	require.NoError(t, db.Get(t.Context(), &count, "SELECT count(*) FROM release_deployments"))
	assert.Equal(t, links, count, message)
}
