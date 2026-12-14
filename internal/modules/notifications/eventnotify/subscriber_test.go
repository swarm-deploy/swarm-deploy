package eventnotify

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/notifications/actions"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/notifications/notifiers"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestSubscriberReturnsDeliveryFailureWithoutPublishing(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{{"success", nil}, {"retry", errors.New("unavailable")}} {
		t.Run(tc.name, func(t *testing.T) {
			notifier := notifiers.NewMockNotifier(gomock.NewController(t))
			event := &events.DeploySuccess{DeployEvent: events.DeployEvent{
				Services: []compose.Service{{Name: "api", Image: "api:1"}},
			}}
			notifier.EXPECT().Notify(gomock.Any(), notifiers.Message{Payload: DeploymentPayload{
				ID: "source", Type: "DeploySuccess", Status: StatusSuccess,
				Services:   []DeploymentService{{Name: "api", Image: "api:1"}},
				OccurredAt: time.Time{}.UTC(),
			}}).Return(notifiers.Receipt{}, tc.err)
			err := NewSubscriber(notifier, actions.NoopBuilder{}).Handle(context.Background(), events.Envelope{ID: "source", Event: event})
			require.ErrorIs(t, err, tc.err)
		})
	}
}

func TestSubscriberEnrichesFromDesiredSnapshotWithoutReleaseProjection(t *testing.T) {
	db := testutil.OpenSQLite(t)
	longBody := strings.Repeat("界", maxNotificationReleaseBodyRunes+20) + " {{ .NotATemplate }}"
	desired := compose.File{
		Path: "compose.yaml", Digest: "source",
		Compose: compose.Compose{Services: compose.Services{
			{Name: "api", Image: "example/api:1"},
			{Name: "worker", Image: "example/worker:1"},
			{Name: "admin", Image: "example/admin:1"},
		}},
		Releases: map[string]compose.ReleaseDescriptor{
			"api":    {Source: "github", ExternalID: "api@1", Author: "alice", Body: longBody},
			"worker": {Source: "github", ExternalID: "worker@1", Author: "bob", Body: "{{ .NotATemplate }}"},
			"admin":  {Source: "github", ExternalID: "admin@1", Author: "carol", Body: "not targeted"},
		},
	}
	prepared, err := deploymentmodel.Prepare(desired)
	require.NoError(t, err)
	startedAt := time.Now().UTC()
	deployment := deploymentmodel.Deployment{
		ID: "deployment-1", Stack: "prod", Commit: "commit", Status: deploymentmodel.Running,
		Phase: deploymentmodel.PhaseApply, StartedAt: startedAt,
	}
	attempt := deploymentmodel.Attempt{
		ID: "attempt-1", DeploymentID: deployment.ID, Number: 1, Status: deploymentmodel.Running,
		Phase: deploymentmodel.PhaseApply, StartedAt: startedAt, TargetServices: []string{"api", "worker"},
	}
	store := deploymentstore.NewStore(db)
	require.NoError(t, store.CreateDeployment(t.Context(), deployment, prepared, attempt))

	notifier := notifiers.NewMockNotifier(gomock.NewController(t))
	event := &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: deployment.ID, AttemptID: attempt.ID, StackName: "prod", Commit: "commit",
		Services: []compose.Service{{Name: "api", Image: "example/api:1"}, {Name: "worker", Image: "example/worker:1"}},
	}}
	excerpt := releaseBodyExcerpt(longBody)
	assert.Equal(t, maxNotificationReleaseBodyRunes, len([]rune(excerpt)))
	assert.True(t, strings.HasSuffix(excerpt, "…"))
	notifier.EXPECT().Notify(gomock.Any(), notifiers.Message{Payload: DeploymentPayload{
		ID: "source", DeploymentID: deployment.ID, AttemptID: attempt.ID,
		Type: "DeploySuccess", Status: StatusSuccess, StackName: "prod", Commit: "commit",
		Services: []DeploymentService{{Name: "api", Image: "example/api:1"}, {Name: "worker", Image: "example/worker:1"}},
		Releases: []DeploymentRelease{
			{ServiceName: "api", Author: "alice", Body: excerpt},
			{ServiceName: "worker", Author: "bob", Body: "{{ .NotATemplate }}"},
		},
		OccurredAt: time.Time{}.UTC(),
	}}).Return(notifiers.Receipt{}, nil)

	err = NewSubscriber(notifier, actions.NoopBuilder{}, store).Handle(
		t.Context(), events.Envelope{ID: "source", Event: event},
	)
	require.NoError(t, err)
}

func TestSubscriberSendsStructuredReleasesToWebhookWithoutMutatingSnapshot(t *testing.T) {
	db := testutil.OpenSQLite(t)
	body := strings.Repeat("界", maxNotificationReleaseBodyRunes+20) + " {{ .NotATemplate }}"
	desired := compose.File{
		Path: "compose.yaml", Digest: "source",
		Compose: compose.Compose{Services: compose.Services{
			{Name: "api", Image: "example/api:1"},
			{Name: "admin", Image: "example/admin:1"},
		}},
		Releases: map[string]compose.ReleaseDescriptor{
			"api":   {Source: "github", ExternalID: "api@1", Author: "alice", Body: body},
			"admin": {Source: "github", ExternalID: "admin@1", Author: "carol", Body: "not targeted"},
		},
	}
	prepared, err := deploymentmodel.Prepare(desired)
	require.NoError(t, err)
	startedAt := time.Now().UTC()
	deployment := deploymentmodel.Deployment{
		ID: "deployment-webhook", Stack: "prod", Commit: "commit", Status: deploymentmodel.Running,
		Phase: deploymentmodel.PhaseApply, StartedAt: startedAt,
	}
	attempt := deploymentmodel.Attempt{
		ID: "attempt-webhook", DeploymentID: deployment.ID, Number: 1, Status: deploymentmodel.Running,
		Phase: deploymentmodel.PhaseApply, StartedAt: startedAt, TargetServices: []string{"api"},
	}
	store := deploymentstore.NewStore(db)
	require.NoError(t, store.CreateDeployment(t.Context(), deployment, prepared, attempt))

	received := make(chan DeploymentPayload, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		var message struct {
			Payload DeploymentPayload `json:"Payload"`
		}
		require.NoError(t, json.UnmarshalRead(request.Body, &message))
		received <- message.Payload
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	notifier := notifiers.NewCustomWebhookNotifier("releases", server.URL, http.MethodPost, nil)
	event := &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: deployment.ID, AttemptID: attempt.ID, StackName: "prod", Commit: "commit",
		Services: []compose.Service{{Name: "api", Image: "example/api:1"}},
	}}
	require.NoError(t, NewSubscriber(notifier, actions.NoopBuilder{}, store).Handle(
		t.Context(), events.Envelope{ID: "source", Event: event},
	))

	payload := <-received
	require.Len(t, payload.Releases, 1)
	assert.Equal(t, "api", payload.Releases[0].ServiceName)
	assert.Equal(t, releaseBodyExcerpt(body), payload.Releases[0].Body)
	assert.NotContains(t, payload.Releases[0].Body, "{{ .NotATemplate }}")
	assert.Equal(t, body, desired.Releases["api"].Body, "presentation enrichment must not mutate snapshot metadata")
}

func TestSubscriberSkipsDeploySuccessWithoutServices(t *testing.T) {
	// No Notify expectation: an Attempt without targets has nothing to announce.
	notifier := notifiers.NewMockNotifier(gomock.NewController(t))
	err := NewSubscriber(notifier, actions.NoopBuilder{}).Handle(context.Background(), events.Envelope{ID: "source", Event: &events.DeploySuccess{}})
	require.NoError(t, err)
}

func TestSubscriberAddsDeploymentAction(t *testing.T) {
	notifier := notifiers.NewMockNotifier(gomock.NewController(t))
	actionBuilder, err := actions.NewBuilder(weblinks.NewRouter("https://swarm.example", "/swarm"), "ru")
	require.NoError(t, err)
	event := &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: "deployment-1", Services: []compose.Service{{Name: "api", Image: "api:1"}},
	}}
	notifier.EXPECT().Notify(gomock.Any(), notifiers.Message{
		Payload: DeploymentPayload{
			ID: "source", DeploymentID: "deployment-1", Type: "DeploySuccess", Status: StatusSuccess,
			Services: []DeploymentService{{Name: "api", Image: "api:1"}}, OccurredAt: time.Time{}.UTC(),
		},
		Actions: []actions.Action{{
			Text: "Деплоймент", URL: "https://swarm.example/swarm/deployments?deployment_id=deployment-1",
		}},
	}).Return(notifiers.Receipt{}, nil)

	err = NewSubscriber(notifier, actionBuilder).Handle(context.Background(), events.Envelope{ID: "source", Event: event})
	require.NoError(t, err)
}
