package tools

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	cluster "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain/journalmock"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestIncidentContextGetValidationAndExecution(t *testing.T) {
	db := testutil.OpenSQLite(t)
	depStore := deploymentstore.NewStore(db)
	alertStore := alertrepository.NewSQLStore(db)
	depSvc := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})

	file := compose.File{Path: "broken.yaml", Compose: compose.Compose{Services: compose.Services{
		{Name: "api", Image: "broken:missing"},
	}}}
	attempt, err := depSvc.StartIfChanged(t.Context(), "testenv-broken", "c0ffee", file, true,
		deploymentcontroller.StartOptions{TargetServices: []string{"api"}})
	require.NoError(t, err)
	require.NoError(t, depSvc.Complete(t.Context(), attempt.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionConvergenceFailed,
	}))
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
		ID: "alert-1", Fingerprint: "fp-1", Kind: alertdomain.AlertKindSyncFailed,
		ResourceType: alertdomain.ResourceTypeStack, ResourceID: "testenv-broken",
		Status: alertdomain.AlertStatusOpen, Title: "Deploy failed", Message: "image not found",
		DeploymentID: attempt.DeploymentID, Occurrences: 1, OpenedAt: now, UpdatedAt: now,
	}))

	repo := git.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().Show(gomock.Any(), "c0ffee").Return(git.Commit{Time: now, Message: "broken"}, nil).AnyTimes()
	agg := aggregation.NewModule(depStore, alertStore, repo, nil)
	tool := NewIncidentContextGet(agg.IncidentDossier, false)

	_, err = tool.Execute(t.Context(), routing.Request{Payload: incidentContextGetRequest{}})
	require.ErrorContains(t, err, "at least one")

	res, err := tool.Execute(t.Context(), routing.Request{
		Payload: incidentContextGetRequest{AlertID: "alert-1"},
	})
	require.NoError(t, err)
	dossier := res.Payload.(incidentdossier.Dossier)
	assert.Equal(t, []string{"alert-1"}, dossier.AlertIDs)
	assert.Equal(t, []string{attempt.DeploymentID}, dossier.DeploymentIDs)
	assert.Equal(t, []incidentdossier.Resource{{Stack: "testenv-broken", Service: "api"}}, dossier.Resources)
	assert.Len(t, dossier.Timelines, 1)

	t.Run("service without stack returns single matching open service alert", func(t *testing.T) {
		require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
			ID: "alert-only-svc", Fingerprint: "fp-only-svc", Kind: alertdomain.AlertKindSyncFailed,
			ResourceType: alertdomain.ResourceTypeService, ResourceID: "solo/payments",
			Status: alertdomain.AlertStatusOpen, Title: "Payments failed", Message: "crash",
			Occurrences: 1, OpenedAt: now, UpdatedAt: now,
		}))

		svcRes, svcErr := tool.Execute(t.Context(), routing.Request{
			Payload: incidentContextGetRequest{Service: "payments"},
		})
		require.NoError(t, svcErr)
		svcDossier := svcRes.Payload.(incidentdossier.Dossier)
		assert.Equal(t, []string{"alert-only-svc"}, svcDossier.AlertIDs)
		assert.Equal(t, []incidentdossier.Resource{{Stack: "solo", Service: "payments"}}, svcDossier.Resources)
	})

	t.Run("service without stack returns ambiguous target error across multiple stacks", func(t *testing.T) {
		require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
			ID: "alert-amb-1", Fingerprint: "fp-amb-1", Kind: alertdomain.AlertKindSyncFailed,
			ResourceType: alertdomain.ResourceTypeService, ResourceID: "stack-a/shared",
			Status: alertdomain.AlertStatusOpen, Title: "A failed", Message: "err",
			Occurrences: 1, OpenedAt: now, UpdatedAt: now,
		}))
		require.NoError(t, alertStore.Create(t.Context(), alertdomain.Alert{
			ID: "alert-amb-2", Fingerprint: "fp-amb-2", Kind: alertdomain.AlertKindSyncFailed,
			ResourceType: alertdomain.ResourceTypeService, ResourceID: "stack-b/shared",
			Status: alertdomain.AlertStatusOpen, Title: "B failed", Message: "err",
			Occurrences: 1, OpenedAt: now, UpdatedAt: now,
		}))

		_, ambErr := tool.Execute(t.Context(), routing.Request{
			Payload: incidentContextGetRequest{Service: "shared"},
		})
		var targetErr *AmbiguousServiceTargetError
		require.ErrorAs(t, ambErr, &targetErr)
		assert.Equal(t, []string{"stack-a/shared", "stack-b/shared"}, targetErr.Candidates)
	})
}

func TestNodeIncidentJournalCoverage(t *testing.T) {
	const maxNodeSampleEvents = 16
	db := testutil.OpenSQLite(t)
	alerts := alertrepository.NewSQLStore(db)
	at := time.Date(2026, 12, 10, 6, 52, 0, 0, time.UTC)
	require.NoError(t, alerts.Create(t.Context(), alertdomain.Alert{
		ID: "a", Fingerprint: alertdomain.NodeDisconnectedFingerprint("n"), Kind: alertdomain.AlertKindNodeDisconnected,
		ResourceType: alertdomain.ResourceTypeNode, ResourceID: "n", Status: alertdomain.AlertStatusOpen,
		OpenedAt: at, UpdatedAt: at, Title: "Node disconnected", Occurrences: 1,
		Message: "worker-1: heartbeat failure",
	}))
	var many []cluster.JournalEvent
	for range maxNodeSampleEvents + 1 {
		many = append(many, cluster.JournalEvent{NodeID: "n", OccurredAt: at, ObjectType: "container", Action: "die"})
	}
	for _, tc := range []struct {
		name       string
		deny, skip bool
		page       cluster.JournalEventPage
		err        error
		status     incidentdossier.SourceStatus
		truncated  bool
		count      int
		reasons    []string
	}{
		{name: "journal forbidden", deny: true, status: incidentdossier.SourceStatusUnchecked},
		{name: "timeline omitted", skip: true},
		{name: "journal failed", err: cluster.ErrJournalUnavailable, status: incidentdossier.SourceStatusError},
		{name: "empty", status: incidentdossier.SourceStatusOK},
		{name: "page limit", page: cluster.JournalEventPage{NextCursor: "more"}, status: incidentdossier.SourceStatusOK, truncated: true},
		{name: "sample limit", page: cluster.JournalEventPage{Events: many}, status: incidentdossier.SourceStatusOK, truncated: true, count: maxNodeSampleEvents},
		{
			name: "node observations with unrelated events", status: incidentdossier.SourceStatusOK, count: 4,
			reasons: []string{"node_disconnected", "node_rebooted", "daemon_restarted", "container_lifecycle"},
			page: cluster.JournalEventPage{Events: []cluster.JournalEvent{
				{NodeID: "n", OccurredAt: at, ObjectType: "node", Action: "disconnected", SeverityReason: "node_disconnected"},
				{NodeID: "n", OccurredAt: at, ObjectType: "daemon", Action: "reload", SeverityReason: "daemon_reloaded"},
				{NodeID: "n", OccurredAt: at, ObjectType: "node", Action: "rebooted", Source: "procfs", SeverityReason: "node_rebooted"},
				{NodeID: "other", OccurredAt: at, ObjectType: "daemon", Action: "restarted", Source: "procfs", SeverityReason: "daemon_restarted"},
				{NodeID: "n", OccurredAt: at, ObjectType: "daemon", Action: "restarted", Source: "procfs", SeverityReason: "daemon_restarted"},
				{NodeID: "n", OccurredAt: at, ObjectType: "container", Action: "start", SeverityReason: "container_lifecycle"},
				{NodeID: "n", OccurredAt: at, ObjectType: "container", Action: "exec_start"},
			}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := journalmock.NewMockJournalReader(gomock.NewController(t))
			builder := incidentdossier.NewBuilder(alerts, deploymentstore.NewStore(db), nil, reader)
			allowed := []string{"incident_context_get"}
			if !tc.deny {
				allowed = append(allowed, "docker_event_list")
			}
			if !tc.deny && !tc.skip {
				reader.EXPECT().SearchEvents(gomock.Any(), cluster.JournalQuery{
					From: at.Add(-time.Minute), To: new(at.Add(5 * time.Minute)), NodeIDs: []string{"n"},
					ObjectTypes: []string{"node", "container", "daemon"}, Ascending: true, Limit: 100,
				}).Return(tc.page, tc.err)
			}
			executor := NewExecutor(Dependencies{
				Metrics:         metrics.NopMCP{},
				Spec:            config.Spec{Assistant: config.AssistantSpec{Tools: allowed}},
				IncidentDossier: builder,
			})
			result, err := executor.tools["incident_context_get"].Execute(t.Context(), routing.Request{
				Payload: incidentContextGetRequest{AlertID: "a", IncludeTimeline: new(!tc.skip)},
			})
			require.NoError(t, err)
			dossier, ok := result.Payload.(incidentdossier.Dossier)
			require.True(t, ok)
			assert.Equal(t, []string{"a"}, dossier.AlertIDs)
			require.Len(t, dossier.Alerts, 1)
			assert.Equal(t, "worker-1: heartbeat failure", dossier.Alerts[0].Message)
			if tc.skip {
				assert.Empty(t, dossier.NodeJournal)
				return
			}
			require.Len(t, dossier.NodeJournal, 1)
			sample := dossier.NodeJournal[0]
			assert.Equal(t, "a", sample.AlertID)
			assert.Equal(t, tc.status, sample.Status)
			assert.Equal(t, tc.truncated, sample.Truncated)
			assert.Len(t, sample.Events, tc.count)
			if tc.reasons != nil {
				var reasons []string
				for _, event := range sample.Events {
					reasons = append(reasons, event.Reason)
				}
				assert.Equal(t, tc.reasons, reasons)
			}
		})
	}
}

func TestMessengerAlertDoesNotBelongToSameNamedStack(t *testing.T) {
	db := testutil.OpenSQLite(t)
	alerts := alertrepository.NewSQLStore(db)
	now := time.Now().UTC()
	for _, alert := range []alertdomain.Alert{
		{ID: "external", Kind: alertdomain.AlertKindMessengerUnavailable, ResourceType: alertdomain.ResourceTypeMessenger},
		{ID: "stack", Kind: alertdomain.AlertKindSyncFailed, ResourceType: alertdomain.ResourceTypeStack},
	} {
		alert.ResourceID, alert.Fingerprint = "telegram", alert.ID
		alert.Status, alert.OpenedAt, alert.UpdatedAt = alertdomain.AlertStatusOpen, now, now
		require.NoError(t, alerts.Create(t.Context(), alert))
	}
	services := NewMockServicesReader(gomock.NewController(t))
	services.EXPECT().List(gomock.Any(), servicedomain.ListFilter{}).Return([]servicedomain.Info{{Stack: "telegram", Name: "bot"}}, nil)
	resolver := NewTargetResolve(services, nil, nil, alerts, nil)
	response, err := resolver.Execute(t.Context(), routing.Request{Payload: targetResolveRequest{Query: "telegram"}})
	require.NoError(t, err)
	target := response.Payload.(targetResolveResponse)
	require.Len(t, target.Candidates, 1)
	assert.Equal(t, []string{"stack"}, target.Candidates[0].OpenAlertIDs)
	require.Len(t, target.RelatedAlerts, 1)
	assert.Equal(t, "stack", target.RelatedAlerts[0].ID)

	builder := incidentdossier.NewBuilder(alerts, deploymentstore.NewStore(db), nil, nil)
	dossier, err := builder.Build(t.Context(), incidentdossier.Request{Stack: "telegram", Service: "bot"})
	require.NoError(t, err)
	assert.Equal(t, []string{"stack"}, dossier.AlertIDs)
}
