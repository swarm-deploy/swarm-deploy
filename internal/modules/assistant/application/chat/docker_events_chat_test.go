package chat

import (
	"context"
	"encoding/json/v2"
	"slices"
	"testing"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/postmortem"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	domain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain/journalmock"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestDockerEventInvestigationAndPostmortemThroughChat(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	reader := journalmock.NewMockJournalReader(gomock.NewController(t))
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	journalEvent := domain.JournalEvent{ID: "event-1", OccurredAt: at, Action: "oom",
		StackName: "prod", ServiceName: "prod_api", Attributes: map[string]string{"exitCode": "137"}}
	reader.EXPECT().SearchEvents(gomock.Any(), domain.JournalQuery{From: at, StackNames: []string{"prod"},
		ServiceNames: []string{"prod_api"}, Limit: 20}).Return(domain.JournalEventPage{Events: []domain.JournalEvent{journalEvent}}, nil)
	reader.EXPECT().SearchEvents(gomock.Any(), domain.JournalQuery{From: at, StackNames: []string{"prod"},
		ServiceNames: []string{"prod_api"}, MinimumSeverity: domain.JournalSeverityError, Limit: 5}).Return(domain.JournalEventPage{Events: []domain.JournalEvent{journalEvent}}, nil)
	reader.EXPECT().GetEvent(gomock.Any(), "event-1").Return(journalEvent, nil)
	generator := postmortem.NewMockGenerator(gomock.NewController(t))
	generator.EXPECT().Generate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, evidence postmortem.Evidence) (postmortem.Generated, assistantdomain.TokenUsage, error) {
		var names []string
		for _, message := range evidence.Messages {
			for _, call := range message.ToolCalls {
				names = append(names, call.Name)
				if call.Name == "docker_event_get" {
					assert.Contains(t, call.Result, `"exitCode":"137"`)
				}
			}
		}
		assert.Contains(t, names, "docker_event_list")
		assert.Contains(t, names, "docker_event_get")
		return postmortem.Generated{Title: "API OOM", Summary: "An OOM event was retained.", Markdown: "# API OOM",
			Resources: []assistantdomain.Resource{{Stack: "prod", Service: "api"}}}, assistantdomain.TokenUsage{}, nil
	})
	pm := postmortem.NewService(assistantrepository.NewPostmortemRepository(db), history, generator, db, "Postmortem created.")
	spec := config.Spec{}
	spec.Cluster.Journal.Endpoint = "node-journal:9000"
	executor := tools.NewExecutor(tools.Dependencies{
		Metrics:     metrics.NopMCP{},
		Spec:        spec,
		Journal:     reader,
		Postmortems: pm,
	})
	completer := assistantdomain.NewMockCompleter(gomock.NewController(t))
	var requests []assistantdomain.CompletionRequest
	toolCall := func(id, name, args string) assistantdomain.CompletionResponse {
		return assistantdomain.CompletionResponse{ToolCalls: []assistantdomain.ModelToolCall{{ID: id, Name: name, Arguments: args}}}
	}
	containsTool := func(req assistantdomain.CompletionRequest, name string) bool {
		return slices.ContainsFunc(req.Tools, func(tool assistantdomain.ModelTool) bool { return tool.Name == name })
	}
	resultFor := func(req assistantdomain.CompletionRequest, id string) string {
		for _, message := range req.Messages {
			if message.ToolCallID == id {
				return message.Content
			}
		}
		return ""
	}
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Times(4).DoAndReturn(func(_ context.Context, req assistantdomain.CompletionRequest) (assistantdomain.CompletionResponse, error) {
		requests = append(requests, req)
		switch len(requests) {
		case 1:
			assert.True(t, containsTool(req, "docker_event_list"))
			assert.False(t, containsTool(req, "docker_event_get"))
			return toolCall("list", "docker_event_list", `{"from":"2026-12-05T10:00:00Z","stack_names":["prod"],"service_names":["prod_api"]}`), nil
		case 2:
			assert.Contains(t, resultFor(req, "list"), "event-1")
			assert.Contains(t, resultFor(req, "list"), `"service_name":"prod_api"`)
			return toolCall("load", engine.ToolLoadToolName, `{"names":["docker_event_get"]}`), nil
		case 3:
			assert.True(t, containsTool(req, "docker_event_get"))
			return toolCall("get", "docker_event_get", `{"id":"event-1"}`), nil
		case 4:
			assert.Contains(t, resultFor(req, "get"), `"exitCode":"137"`)
			return toolCall("pm", "postmortem_generate", `{}`), nil
		default:
			t.Error("unexpected model completion")
			return assistantdomain.CompletionResponse{}, nil
		}
	})
	service := newTestChatService(Config{
		Localizer: testAssistantTexts(t, "en"), SystemTimezone: time.UTC, Enabled: true, ModelName: "test-model",
		MaxTokens: 200, ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
	}, newTestConversationStorage(), serviceStore(t, nil), completer, executor,
		&dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	response := service.Chat(t.Context(), assistantdomain.ChatRequest{Message: "Investigate OOM for prod/api and produce a postmortem"})
	require.Equal(t, assistantdomain.StatusCompleted, response.Status, response.ErrorMessage)
	require.Len(t, response.Artifacts, 1)
	assert.Equal(t, assistantdomain.ArtifactTypePostmortem, response.Artifacts[0].Type)
	chat, found, err := service.GetChat(t.Context(), response.ConversationID)
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, chat.IncidentInvestigation)
}

func TestHistoricalNodeDisconnectPostmortemThroughChat(t *testing.T) {
	ctrl := gomock.NewController(t)
	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	alerts := alertrepository.NewSQLStore(db)
	reader := journalmock.NewMockJournalReader(ctrl)
	dossiers := incidentdossier.NewBuilder(alerts, deploymentstore.NewStore(db), nil, reader)
	opened := time.Date(2026, 12, 10, 6, 51, 59, 0, time.UTC)
	recovered := opened.Add(2 * time.Second)
	var calls []assistantdomain.ModelToolCall
	for _, node := range []string{"manager", "worker-a", "worker-b"} {
		id := "alert-" + node
		require.NoError(t, alerts.Create(t.Context(), alertdomain.Alert{
			ID: id, Fingerprint: alertdomain.NodeDisconnectedFingerprint(node), Kind: alertdomain.AlertKindNodeDisconnected,
			Status: alertdomain.AlertStatusResolved, ResourceType: alertdomain.ResourceTypeNode, ResourceID: node,
			Title: "Node disconnected", Occurrences: 1, OpenedAt: opened, UpdatedAt: recovered, ResolvedAt: &recovered,
		}))
		reader.EXPECT().SearchEvents(gomock.Any(), domain.JournalQuery{
			From: opened.Add(-time.Minute), To: new(recovered.Add(5 * time.Minute)),
			NodeIDs: []string{node}, ObjectTypes: []string{"node", "container", "daemon"}, Ascending: true, Limit: 100,
		}).Return(domain.JournalEventPage{Events: []domain.JournalEvent{
			{ID: "exit-" + node, NodeID: node, OccurredAt: opened.Add(20 * time.Second), ObjectType: "container",
				Action: "die", StackName: "prod", ServiceName: "prod_api", TaskID: "old-" + node, ExitCode: new(int32(137)),
				Attributes: map[string]string{"private": "do-not-export"}},
			{ID: "start-" + node, NodeID: node, OccurredAt: opened.Add(30 * time.Second), ObjectType: "container",
				Action: "start", StackName: "prod", ServiceName: "prod_api", TaskID: "new-" + node},
		}}, nil).Times(2)
		calls = append(calls, assistantdomain.ModelToolCall{ID: node, Name: "incident_context_get", Arguments: `{"alert_id":"` + id + `"}`})
	}
	localizer := testAssistantTexts(t, "en")
	completer := assistantdomain.NewMockCompleter(ctrl)
	renderer, err := postmortem.NewMarkdownRenderer(localizer.Text)
	require.NoError(t, err)
	generator := postmortem.NewProviderGenerator(completer, "test-model", 800, "", "", renderer)
	pm := postmortem.NewService(
		assistantrepository.NewPostmortemRepository(db), history, generator, db, "Created",
		postmortem.WithDossiers(dossiers, true),
	)
	executor := tools.NewExecutor(tools.Dependencies{
		Metrics:         metrics.NopMCP{},
		Journal:         reader,
		IncidentDossier: dossiers,
		Postmortems:     pm,
	})
	gomock.InOrder(
		completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(assistantdomain.CompletionResponse{ToolCalls: calls}, nil),
		completer.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req assistantdomain.CompletionRequest) (assistantdomain.CompletionResponse, error) {
			var results []string
			for _, msg := range req.Messages {
				if msg.ToolCallID != "" {
					results = append(results, msg.Content)
				}
			}
			assert.Len(t, results, 3)
			for _, result := range results {
				assert.Contains(t, result, `"node_journal"`)
				assert.Contains(t, result, "2026-12-10T06:52:19Z")
				assert.NotContains(t, result, "do-not-export")
			}
			return assistantdomain.CompletionResponse{ToolCalls: []assistantdomain.ModelToolCall{{ID: "pm", Name: "postmortem_generate", Arguments: "{}"}}}, nil
		}),
		completer.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req assistantdomain.CompletionRequest) (assistantdomain.CompletionResponse, error) {
			require.NotNil(t, req.StructuredOutput)
			payload := req.Messages[1].Content
			assert.Contains(t, payload, `"dossier":`)
			assert.Contains(t, payload, `"node_journal":[`)
			assert.Contains(t, payload, `"stack_name":"prod"`)
			for _, call := range calls {
				assert.Contains(t, payload, "exit-"+call.ID)
				assert.Contains(t, payload, "start-"+call.ID)
			}
			return assistantdomain.CompletionResponse{Content: `{"title":"Node outage","summary":"Three nodes disconnected.",
				"resources":[],"impact":"","timeline":[],"root_cause":"","resolution":"","corrective_actions":[],
				"references":{"alert_ids":[],"deployment_ids":[]},"incident_started_at":null,"incident_ended_at":null}`}, nil
		}),
	)
	service := newTestChatService(Config{
		Localizer: localizer, SystemTimezone: time.UTC, Enabled: true, ModelName: "test-model",
		MaxTokens: 200, ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
	}, newTestConversationStorage(), serviceStore(t, nil), completer, executor,
		&dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	response := service.Chat(t.Context(), assistantdomain.ChatRequest{Message: "Investigate node_disconnected and mass restarts two days ago. Create a postmortem."})
	require.Equal(t, assistantdomain.StatusCompleted, response.Status, response.ErrorMessage)
	require.Len(t, response.Artifacts, 1)
	saved, err := pm.Get(t.Context(), response.Artifacts[0].ID)
	require.NoError(t, err)
	assert.Empty(t, saved.RootCause)
	assert.Empty(t, saved.References.DeploymentIDs)
	assert.ElementsMatch(t, []string{"alert-manager", "alert-worker-a", "alert-worker-b"}, saved.References.AlertIDs)
}

func TestMessengerAlertWithConcurrentBotFailures(t *testing.T) {
	ctrl := gomock.NewController(t)
	db := testutil.OpenSQLite(t)
	alerts := alertrepository.NewSQLStore(db)
	const alertID = "00000000-0000-4000-8000-000000000001"
	opened := time.Date(2026, 12, 15, 18, 9, 6, 0, time.UTC)
	recovered := opened.Add(time.Second)
	require.NoError(t, alerts.Create(t.Context(), alertdomain.Alert{
		ID: alertID, Fingerprint: alertdomain.MessengerFingerprint(alertdomain.AlertKindMessengerUnavailable, "telegram"),
		Kind: alertdomain.AlertKindMessengerUnavailable, ResourceType: alertdomain.ResourceTypeMessenger, ResourceID: "telegram",
		Title: "Messenger unavailable", Message: "Messenger connection failed", ErrorCode: "connection_failed",
		Status: alertdomain.AlertStatusResolved, Occurrences: 1, OpenedAt: opened, UpdatedAt: recovered, ResolvedAt: &recovered,
		Resolution: &alertdomain.AlertResolution{Reason: alertdomain.ResolutionReasonRecovered, Message: "Messenger connectivity recovered"},
	}))
	const bot = "infra_assistant-telegram-bot"
	journal := journalmock.NewMockJournalReader(ctrl)
	journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(domain.JournalEventPage{Events: []domain.JournalEvent{
		{ID: "exit-1", ServiceName: bot, OccurredAt: opened, Action: "die", ExitCode: new(int32(1))},
		{ID: "exit-2", ServiceName: bot, OccurredAt: recovered, Action: "die", ExitCode: new(int32(1))},
	}}, nil)
	dossiers := incidentdossier.NewBuilder(alerts, deploymentstore.NewStore(db), nil, journal)
	history := assistantrepository.NewConversationHistoryRepository(db)
	localizer := testAssistantTexts(t, "en")
	renderer, err := postmortem.NewMarkdownRenderer(localizer.Text)
	require.NoError(t, err)
	completer := assistantdomain.NewMockCompleter(ctrl)
	generator := postmortem.NewProviderGenerator(completer, "test-model", 800, "", "", renderer)
	pm := postmortem.NewService(assistantrepository.NewPostmortemRepository(db), history, generator, db, "Created",
		postmortem.WithDossiers(dossiers, true))
	executor := tools.NewExecutor(tools.Dependencies{
		Metrics: metrics.NopMCP{}, Journal: journal, IncidentDossier: dossiers, Postmortems: pm,
	})
	gomock.InOrder(
		completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(assistantdomain.CompletionResponse{
			ToolCalls: []assistantdomain.ModelToolCall{
				{ID: "incident", Name: "incident_context_get", Arguments: `{"alert_id":"` + alertID + `"}`},
				{ID: "events", Name: "docker_event_list", Arguments: `{"from":"2026-12-15T18:05:00Z","to":"2026-12-15T18:11:00Z","minimum_severity":"error"}`},
			},
		}, nil),
		completer.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req assistantdomain.CompletionRequest) (assistantdomain.CompletionResponse, error) {
			assert.Contains(t, req.Messages[0].Content, "Similar names and overlapping events are insufficient")
			results := map[string]string{}
			for _, msg := range req.Messages {
				results[msg.ToolCallID] = msg.Content
			}
			assert.Contains(t, results["events"], bot)
			assert.Contains(t, results["events"], `"exit_code":1`)
			var incident incidentdossier.Dossier
			require.NoError(t, json.Unmarshal([]byte(results["incident"]), &incident))
			require.Len(t, incident.Alerts, 1)
			alert := incident.Alerts[0]
			assert.Equal(t, "connection_failed", alert.ErrorCode)
			require.NotNil(t, alert.Context)
			assert.Equal(t, "swarm-deploy", alert.Context.Component)
			assert.Equal(t, "notifications", alert.Context.Module)
			assert.Contains(t, alert.Context.Description, "external messenger API")
			assert.Empty(t, incident.Resources)
			assert.Empty(t, incident.DeploymentIDs)
			assert.Empty(t, incident.NodeJournal)
			return assistantdomain.CompletionResponse{ToolCalls: []assistantdomain.ModelToolCall{
				{ID: "pm", Name: "postmortem_generate", Arguments: "{}"},
			}}, nil
		}),
		completer.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req assistantdomain.CompletionRequest) (assistantdomain.CompletionResponse, error) {
			require.NotNil(t, req.StructuredOutput)
			assert.Contains(t, req.Messages[0].Content, "cannot establish a causal link")
			var evidence postmortem.Evidence
			require.NoError(t, json.Unmarshal([]byte(req.Messages[1].Content), &evidence))
			require.NotNil(t, evidence.Dossier)
			require.Len(t, evidence.Dossier.Alerts, 1)
			require.NotNil(t, evidence.Dossier.Alerts[0].Context)
			assert.Equal(t, "notifications", evidence.Dossier.Alerts[0].Context.Module)
			// A model may still suggest the unrelated workload from the broad Docker event search.
			return assistantdomain.CompletionResponse{Content: `{"title":"Messenger unavailable","summary":"Notification request failed.",
				"resources":[{"stack":"infra","service":"assistant-telegram-bot"}],"impact":"","timeline":[],"root_cause":"",
				"resolution":"","corrective_actions":[],"references":{"alert_ids":[],"deployment_ids":[]},
				"incident_started_at":null,"incident_ended_at":null}`}, nil
		}),
	)
	service := newTestChatService(Config{
		Localizer: localizer, SystemTimezone: time.UTC, Enabled: true, ModelName: "test-model",
		MaxTokens: 200, ConversationInMemoryTTL: time.Hour, ConversationHistory: history,
	}, newTestConversationStorage(), serviceStore(t, nil), completer, executor, &dispatcher.NopDispatcher{}, metrics.NopAssistant{})
	response := service.Chat(t.Context(), assistantdomain.ChatRequest{
		Message: "Investigate this alert using deployment and cluster data and create a postmortem.",
		Context: []assistantdomain.MessageContext{assistantdomain.NewMessageContext(assistantdomain.AlertContextParams{AlertID: alertID})},
	})
	require.Equal(t, assistantdomain.StatusCompleted, response.Status, response.ErrorMessage)
	require.Len(t, response.Artifacts, 1)
	saved, err := pm.Get(t.Context(), response.Artifacts[0].ID)
	require.NoError(t, err)
	assert.Empty(t, saved.Resources)
	assert.Equal(t, []string{alertID}, saved.References.AlertIDs)
}
