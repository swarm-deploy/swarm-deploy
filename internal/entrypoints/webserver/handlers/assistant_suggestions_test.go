package handlers

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	eventbus "github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
)

const suggestionAlertID = "550e8400-e29b-41d4-a716-446655440000"

func TestAssistantSuggestionsReturnsAllSourcesInDeterministicOrder(t *testing.T) {
	deploymentDB := testutil.OpenSQLite(t)
	createSuccessfulDeployment(t, deploymentDB, "monitoring", assistantCompose("ip-scanner"), "deploy-1")
	alerts := alertrepository.NewSQLStore(testutil.OpenSQLite(t))
	openedAt := time.Date(2026, time.October, 21, 17, 30, 0, 0, time.FixedZone("offset", 2*60*60))
	resolvedAt := openedAt.Add(time.Hour)
	require.NoError(t, alerts.Create(t.Context(), alertdomain.Alert{
		ID: suggestionAlertID, Fingerprint: "sync_failed:stack:auth", Kind: alertdomain.AlertKindSyncFailed,
		ResourceType: alertdomain.ResourceTypeStack, ResourceID: "auth", Status: alertdomain.AlertStatusResolved,
		Title: "do not expose this title", Message: "password=do-not-expose", DeploymentID: "deployment-123",
		FailureStage: "apply", ErrorCode: "apply_failed", Commit: "abc123", Occurrences: 1,
		OpenedAt: openedAt, UpdatedAt: resolvedAt, ResolvedAt: &resolvedAt,
	}))

	for _, tc := range []struct {
		locale, serviceTitle, servicePrompt, alertTitle, clusterTitle, clusterPrompt, deploymentsTitle, deploymentsPrompt string
		alertPrompt                                                                                                       string
	}{
		{
			locale:            "en",
			serviceTitle:      "Analyze logs of service ip-scanner",
			servicePrompt:     "Analyze recent logs for this service. Identify errors, warnings, and suspicious behavior.",
			alertTitle:        "Why did the deployment of auth fail?",
			clusterTitle:      "Explain the current cluster state",
			clusterPrompt:     "Explain the current cluster state. Highlight unhealthy services, unavailable nodes, and important issues.",
			deploymentsTitle:  "What was deployed today?",
			deploymentsPrompt: "What was deployed today? Summarize deployments, affected services, and their results.",
			alertPrompt:       "Investigate this alert. Verify the root cause against actual deployment and cluster data.",
		},
		{
			locale:            "ru",
			serviceTitle:      "Проанализировать логи сервиса ip-scanner",
			servicePrompt:     "Проанализируй недавние логи этого сервиса. Проверь ошибки, предупреждения и подозрительное поведение.",
			alertTitle:        "Почему не удался деплой стека auth?",
			clusterTitle:      "Объяснить текущее состояние кластера",
			clusterPrompt:     "Объясни текущее состояние кластера. Укажи сервисы с проблемами, недоступные узлы и другие важные проблемы.",
			deploymentsTitle:  "Что развернули сегодня?",
			deploymentsPrompt: "Что развернули сегодня? Кратко опиши деплои, затронутые сервисы и результаты.",
			alertPrompt:       "Расследуй этот алерт. Проверь причину по фактическим данным деплоя и кластера.",
		},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			response, body := requestAssistantSuggestions(t, tc.locale, &handler{
				deployments: deploymentstore.NewStore(deploymentDB),
				alerts:      alerts,
			})

			require.Len(t, response.Suggestions, 4)
			assert.Equal(t, []string{
				"latest-service-logs", "latest-alert", "cluster-state", "today-deployments",
			}, suggestionIDs(response.Suggestions))
			assert.Equal(t, tc.serviceTitle, response.Suggestions[0].Title)
			assert.Equal(t, tc.servicePrompt, response.Suggestions[0].Prompt)
			alert := response.Suggestions[1]
			assert.Equal(t, tc.alertTitle, alert.Title)
			assert.Equal(t, tc.alertPrompt, alert.Prompt)
			require.Len(t, response.Suggestions[0].Context, 1)
			assert.Equal(t, generated.AssistantContextServiceParams{Stack: "monitoring", Service: "ip-scanner"},
				response.Suggestions[0].Context[0].AssistantContextService.Params)
			require.Len(t, alert.Context, 1)
			assert.Equal(t, suggestionAlertID, alert.Context[0].AssistantContextAlert.Params.AlertID)
			assert.Empty(t, response.Suggestions[2].Context)
			assert.Empty(t, response.Suggestions[3].Context)
			assert.NotContains(t, string(body), "deployment-123")
			assert.NotContains(t, string(body), "abc123")
			assert.Equal(t, tc.clusterTitle, response.Suggestions[2].Title)
			assert.Equal(t, tc.clusterPrompt, response.Suggestions[2].Prompt)
			assert.Equal(t, tc.deploymentsTitle, response.Suggestions[3].Title)
			assert.Equal(t, tc.deploymentsPrompt, response.Suggestions[3].Prompt)
			assert.NotContains(t, string(body), "do-not-expose")
			assert.NotContains(t, string(body), "do not expose this title")
		})
	}
}

func TestAssistantSuggestionsUsesServiceFromLatestSuccessfulAttempt(t *testing.T) {
	db := testutil.OpenSQLite(t)
	createSuccessfulDeployment(t, db, "app", assistantCompose("api"), "baseline")
	withWorker := compose.File{Compose: compose.Compose{Services: compose.Services{
		{Name: "api", Image: "api:1"},
		{Name: "worker", Image: "worker:1"},
	}}}
	createSuccessfulDeployment(t, db, "app", withWorker, "worker")
	withNetwork := withWorker
	withNetwork.Compose.Networks = map[string]compose.Network{"frontend": {Name: "frontend"}}
	createSuccessfulDeployment(t, db, "app", withNetwork, "network-only")

	response, _ := requestAssistantSuggestions(t, "en", &handler{
		deployments: deploymentstore.NewStore(db),
		alerts:      alertrepository.NewSQLStore(testutil.OpenSQLite(t)),
	})

	require.Len(t, response.Suggestions, 3)
	assert.Equal(t, "latest-service-logs", response.Suggestions[0].ID)
	assert.Equal(t, "Analyze logs of service api", response.Suggestions[0].Title)
	require.Len(t, response.Suggestions[0].Context, 1)
	assert.Equal(t, generated.AssistantContextServiceParams{Stack: "app", Service: "api"}, response.Suggestions[0].Context[0].AssistantContextService.Params)
}

func TestAssistantSuggestionsSelectsLatestAlertByCreationTime(t *testing.T) {
	alerts := alertrepository.NewSQLStore(testutil.OpenSQLite(t))
	base := time.Date(2026, time.October, 21, 10, 0, 0, 0, time.UTC)
	require.NoError(t, alerts.Create(t.Context(), alertdomain.Alert{
		ID: "550e8400-e29b-41d4-a716-446655440001", Fingerprint: "older", Kind: alertdomain.AlertKindNodeDisconnected,
		ResourceType: alertdomain.ResourceTypeNode, ResourceID: "worker-old", Status: alertdomain.AlertStatusOpen,
		OpenedAt: base, UpdatedAt: base.Add(3 * time.Hour),
	}))
	closedAt := base.Add(2 * time.Hour)
	require.NoError(t, alerts.Create(t.Context(), alertdomain.Alert{
		ID: suggestionAlertID, Fingerprint: "newer", Kind: alertdomain.AlertKindNodeDisconnected,
		ResourceType: alertdomain.ResourceTypeNode, ResourceID: "worker-2", Status: alertdomain.AlertStatusResolved,
		OpenedAt: base.Add(time.Hour), UpdatedAt: closedAt, ResolvedAt: &closedAt,
	}))

	response, _ := requestAssistantSuggestions(t, "en", &handler{
		deployments: deploymentstore.NewStore(testutil.OpenSQLite(t)),
		alerts:      alerts,
	})

	require.Len(t, response.Suggestions, 3)
	assert.Equal(t, "latest-alert", response.Suggestions[0].ID)
	assert.Equal(t, "Why is node worker-2 unavailable?", response.Suggestions[0].Title)
	require.Len(t, response.Suggestions[0].Context, 1)
	assert.Equal(t, suggestionAlertID, response.Suggestions[0].Context[0].AssistantContextAlert.Params.AlertID)
}

func TestAssistantSuggestionsSelectsLatestAlertAfterBulkResolution(t *testing.T) {
	ctx := t.Context()
	alerts := alertrepository.NewSQLStore(testutil.OpenSQLite(t))
	openedAt := time.Date(2026, time.October, 21, 12, 0, 0, 0, time.UTC)
	require.NoError(t, alerts.Create(ctx, alertdomain.Alert{
		ID: suggestionAlertID, Fingerprint: alertdomain.NodeDisconnectedFingerprint("worker-new"),
		Kind: alertdomain.AlertKindNodeDisconnected, ResourceType: alertdomain.ResourceTypeNode,
		ResourceID: "worker-new", Status: alertdomain.AlertStatusOpen, OpenedAt: openedAt, UpdatedAt: openedAt,
	}))

	// All 100 most recent updates belong to incidents opened before the node disconnected.
	resolvedAt := openedAt.Add(time.Hour)
	for i := range 100 {
		service := fmt.Sprintf("svc-%03d", i)
		require.NoError(t, alerts.Create(ctx, alertdomain.Alert{
			ID: service, Fingerprint: alertdomain.ServiceDriftFingerprint("app", service),
			Kind: alertdomain.AlertKindServiceDrift, ResourceType: alertdomain.ResourceTypeService,
			ResourceID: "app/" + service, Status: alertdomain.AlertStatusResolved,
			OpenedAt: openedAt.Add(-time.Hour), UpdatedAt: resolvedAt, ResolvedAt: &resolvedAt,
		}))
	}

	response, _ := requestAssistantSuggestions(t, "en", &handler{
		deployments: deploymentstore.NewStore(testutil.OpenSQLite(t)),
		alerts:      alerts,
	})
	require.NotEmpty(t, response.Suggestions)
	suggestion := response.Suggestions[0]
	require.Equal(t, "latest-alert", suggestion.ID)
	assert.Equal(t, "Why is node worker-new unavailable?", suggestion.Title)
	require.Len(t, suggestion.Context, 1)
	assert.Equal(t, suggestionAlertID, suggestion.Context[0].AssistantContextAlert.Params.AlertID)
}

func TestAlertSuggestionQuestionTemplates(t *testing.T) {
	createdAt := time.Date(2026, time.October, 21, 12, 0, 0, 0, time.UTC)
	testCases := []struct {
		name         string
		kind         alertdomain.AlertKind
		resourceType alertdomain.ResourceType
		resourceID   string
		want         string
	}{
		{name: "deployment", kind: alertdomain.AlertKindSyncFailed, resourceType: alertdomain.ResourceTypeStack,
			resourceID: "payments", want: "Why did the deployment of payments fail?"},
		{name: "git", kind: alertdomain.AlertKindGitRepositoryUnavailable,
			resourceType: alertdomain.ResourceTypeRepository, resourceID: "origin", want: "Why is Git connectivity unavailable?"},
		{name: "node", kind: alertdomain.AlertKindNodeDisconnected, resourceType: alertdomain.ResourceTypeNode,
			resourceID: "worker-2", want: "Why is node worker-2 unavailable?"},
		{name: "unknown", kind: alertdomain.AlertKind("future_kind"), resourceType: alertdomain.ResourceType("service"),
			resourceID: "nginx", want: "What caused the alert for service nginx?"},
		{name: "unknown without resource", kind: alertdomain.AlertKind("future_kind"), want: "What caused this alert?"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			suggestion, ok := assistantAlertSuggestion(newTestAssistantTexts(t, "en"), alertdomain.Alert{
				ID: suggestionAlertID, Kind: testCase.kind, ResourceType: testCase.resourceType,
				ResourceID: testCase.resourceID, OpenedAt: createdAt,
			})
			require.True(t, ok)
			assert.Equal(t, testCase.want, suggestion.Title)
			assert.NotContains(t, suggestion.Prompt, suggestionAlertID)
		})
	}
}

func TestAssistantSuggestionsUnknownAlertKindOmitsUnavailableContext(t *testing.T) {
	alerts := alertrepository.NewSQLStore(testutil.OpenSQLite(t))
	openedAt := time.Date(2026, time.October, 21, 12, 0, 0, 0, time.UTC)
	require.NoError(t, alerts.Create(t.Context(), alertdomain.Alert{
		ID: suggestionAlertID, Fingerprint: "future", Kind: alertdomain.AlertKind("future_kind"),
		ResourceType: alertdomain.ResourceType("service"), ResourceID: "nginx",
		Status: alertdomain.AlertStatusOpen, OpenedAt: openedAt, UpdatedAt: openedAt,
		ErrorCode: "apply_failed\nextra", FailureStage: "\t",
		Title: "hidden title", Message: "raw stack trace must not be exposed",
	}))
	deployments := deploymentstore.NewStore(testutil.OpenSQLite(t))
	for _, tc := range []struct{ locale, title string }{
		{"en", "What caused the alert for service nginx?"},
		{"ru", "Что вызвало алерт для ресурса service nginx?"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			response, body := requestAssistantSuggestions(t, tc.locale, &handler{deployments: deployments, alerts: alerts})
			require.Equal(t, []string{"latest-alert", "cluster-state", "today-deployments"}, suggestionIDs(response.Suggestions))
			suggestion := response.Suggestions[0]
			assert.Equal(t, tc.title, suggestion.Title)
			assert.NotContains(t, suggestion.Prompt, "nginx")
			require.Len(t, suggestion.Context, 1)
			assert.Equal(t, suggestionAlertID, suggestion.Context[0].AssistantContextAlert.Params.AlertID)
			for _, metadata := range []string{"future_kind", "apply_failed", "hidden title", "raw stack trace"} {
				assert.NotContains(t, string(body), metadata)
			}
		})
	}
}

func TestAssistantSuggestionsSkipInvalidReferences(t *testing.T) {
	alerts := alertrepository.NewSQLStore(testutil.OpenSQLite(t))
	now := time.Now().UTC()
	require.NoError(t, alerts.Create(t.Context(), alertdomain.Alert{
		ID: "invalid", Fingerprint: "test", Kind: alertdomain.AlertKindSyncFailed, ResourceType: alertdomain.ResourceTypeStack,
		ResourceID: "app", Status: alertdomain.AlertStatusOpen, OpenedAt: now, UpdatedAt: now,
	}))
	db := testutil.OpenSQLite(t)
	createSuccessfulDeployment(t, db, "app", assistantCompose("bad service"), "deploy")
	response, _ := requestAssistantSuggestions(t, "en", &handler{deployments: deploymentstore.NewStore(db), alerts: alerts})
	assert.Equal(t, []string{"cluster-state", "today-deployments"}, suggestionIDs(response.Suggestions))
}

func TestAssistantSuggestionsDynamicFailuresRemainHTTP200(t *testing.T) {
	testCases := []struct {
		name                  string
		deploymentUnavailable bool
		alertUnavailable      bool
		withDeployment        bool
		withAlert             bool
		wantIDs               []string
	}{
		{
			name: "deployment repository error", deploymentUnavailable: true, withAlert: true,
			wantIDs: []string{"latest-alert", "cluster-state", "today-deployments"},
		},
		{
			name: "alert repository error", alertUnavailable: true, withDeployment: true,
			wantIDs: []string{"latest-service-logs", "cluster-state", "today-deployments"},
		},
		{
			name: "both repositories error", deploymentUnavailable: true, alertUnavailable: true,
			wantIDs: []string{"cluster-state", "today-deployments"},
		},
		{
			name:    "no dynamic records",
			wantIDs: []string{"cluster-state", "today-deployments"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			deploymentDB := openSuggestionDatabase(t)
			if testCase.withDeployment {
				createSuccessfulDeployment(t, deploymentDB, "app", assistantCompose("api"), "deploy")
			}
			alertDB := openSuggestionDatabase(t)
			alerts := alertrepository.NewSQLStore(alertDB)
			if testCase.withAlert {
				require.NoError(t, alerts.Create(t.Context(), alertdomain.Alert{
					ID: suggestionAlertID, Fingerprint: "alert", Kind: alertdomain.AlertKindGitRepositoryUnavailable,
					ResourceType: alertdomain.ResourceTypeRepository, ResourceID: "origin",
					Status: alertdomain.AlertStatusOpen, OpenedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
				}))
			}
			if testCase.deploymentUnavailable {
				require.NoError(t, deploymentDB.Close())
			} else {
				t.Cleanup(func() { require.NoError(t, deploymentDB.Close()) })
			}
			if testCase.alertUnavailable {
				require.NoError(t, alertDB.Close())
			} else {
				t.Cleanup(func() { require.NoError(t, alertDB.Close()) })
			}

			var logs bytes.Buffer
			previousLogger := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previousLogger) })
			for _, tc := range []struct{ locale, clusterTitle, deployTitle string }{
				{"en", "Explain the current cluster state", "What was deployed today?"},
				{"ru", "Объяснить текущее состояние кластера", "Что развернули сегодня?"},
			} {
				response, body := requestAssistantSuggestions(t, tc.locale, &handler{
					deployments: deploymentstore.NewStore(deploymentDB),
					alerts:      alerts,
				})
				require.Equal(t, testCase.wantIDs, suggestionIDs(response.Suggestions))
				assert.Equal(t, tc.clusterTitle, response.Suggestions[len(response.Suggestions)-2].Title)
				assert.Equal(t, tc.deployTitle, response.Suggestions[len(response.Suggestions)-1].Title)
				assert.NotContains(t, string(body), "database is closed")
			}
			if testCase.deploymentUnavailable {
				assert.Contains(t, logs.String(), "failed to retrieve assistant deployment suggestion")
			}
			if testCase.alertUnavailable {
				assert.Contains(t, logs.String(), "failed to retrieve assistant alert suggestion")
			}
		})
	}
}

func assistantCompose(serviceName string) compose.File {
	return compose.File{Compose: compose.Compose{Services: compose.Services{{Name: serviceName, Image: serviceName + ":1"}}}}
}

func createSuccessfulDeployment(
	t *testing.T,
	db storage.Database,
	stack string,
	file compose.File,
	commit string,
) {
	t.Helper()
	publisher := eventbus.NewOutboxDispatcher(outbox.New(db))
	service := deploymentcontroller.NewService(db, publisher)
	attempt, err := service.StartIfChanged(
		t.Context(), stack, commit, file, true, deploymentcontroller.StartOptions{TargetServices: file.Compose.Services.Names()},
	)
	require.NoError(t, err)
	require.NotNil(t, attempt)
	require.NoError(t, service.Complete(t.Context(), attempt.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionSucceeded,
	}))
}

func openSuggestionDatabase(t *testing.T) storage.Database {
	t.Helper()
	db, err := storage.OpenSQLite(context.Background(), t.TempDir())
	require.NoError(t, err)
	return db
}

func requestAssistantSuggestions(
	t *testing.T,
	locale string,
	h *handler,
) (generated.AssistantSuggestionsResponse, []byte) {
	t.Helper()
	h.assistantTexts = newTestAssistantTexts(t, locale)
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/assistant/suggestions", nil)
	server.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var response generated.AssistantSuggestionsResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.NoError(t, response.Validate())
	return response, recorder.Body.Bytes()
}

func suggestionIDs(suggestions []generated.AssistantSuggestion) []string {
	ids := make([]string, 0, len(suggestions))
	for _, suggestion := range suggestions {
		ids = append(ids, suggestion.ID)
	}
	return ids
}

func newTestAssistantTexts(t *testing.T, locale string) *texts.Localizer {
	t.Helper()
	localizer, err := texts.New(locale)
	require.NoError(t, err)
	return localizer
}
