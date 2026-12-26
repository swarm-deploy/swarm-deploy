package postmortem

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	"go.uber.org/mock/gomock"
)

func TestProviderGeneratorUsesToolEvidenceWithoutInventedMessageTimes(t *testing.T) {
	completer := domain.NewMockCompleter(gomock.NewController(t))
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, request domain.CompletionRequest) (domain.CompletionResponse, error) {
			require.Len(t, request.Messages, 2)
			require.NotNil(t, request.StructuredOutput)
			assert.Equal(t, "assistant_postmortem", request.StructuredOutput.Name)
			schema, ok := request.StructuredOutput.Schema.(map[string]any)
			require.True(t, ok)
			properties, ok := schema["properties"].(map[string]any)
			require.True(t, ok)
			assert.NotContains(t, properties, "markdown")
			assert.Contains(t, request.Messages[1].Content, `"name":"alert_get"`)
			assert.Contains(t, request.Messages[1].Content, "deployment_id")
			assert.Contains(t, request.Messages[1].Content, "deployment-1")
			assert.Contains(t, request.Messages[1].Content, `"alert_ids":["alert-1"]`)
			assert.Contains(t, request.Messages[1].Content, `"deployment_ids":["deployment-1"]`)
			assert.NotContains(t, request.Messages[1].Content, "timestamp")
			assert.NotContains(t, request.Messages[1].Content, "2026-12-01T10:00:00Z")
			assert.Equal(t, "low", request.ReasoningEffort)
			assert.GreaterOrEqual(t, request.MaxTokens, postmortemReasoningMinMaxTokens)
			assert.Contains(t, request.Messages[0].Content, "Reply in Russian.")
			return domain.CompletionResponse{Content: `{
				"title":"API outage","summary":"summary","resources":[],"impact":"","timeline":[],
				"root_cause":"","resolution":"","corrective_actions":[],
				"references":{"alert_ids":["alert-1"],"deployment_ids":["deployment-1"]},
				"incident_started_at":null,"incident_ended_at":null
			}`}, nil
		},
	)
	generator := NewProviderGenerator(
		completer, "test-model", 800, "low", "Reply in Russian.", newTestMarkdownRenderer(t),
	)
	chatCreatedAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	evidence := evidenceFromChat(domain.Chat{CreatedAt: chatCreatedAt, Turns: []domain.Turn{
		{Role: "user", Content: "Investigate api"},
		{Role: "assistant", Content: "Found it", ToolCalls: []domain.ToolCall{{
			Name: "alert_get", Result: `{"id":"alert-1","deployment_id":"deployment-1"}`,
		}}},
	}})

	generated, _, err := generator.Generate(t.Context(), evidence)
	require.NoError(t, err)
	assert.Nil(t, generated.IncidentStartedAt)
	assert.Nil(t, generated.IncidentEndedAt)
	assert.Equal(t, []string{"deployment-1"}, generated.References.DeploymentIDs)
	assert.Contains(t, generated.Markdown, "# API outage")
	assert.False(t, strings.Contains(generated.Markdown, chatCreatedAt.Format(time.RFC3339)))
}

func TestEvidenceFromChatKeepsDiagnosticCallsWithoutActivityMetadata(t *testing.T) {
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	diagnostic := domain.ToolCall{Name: "alert_list", Arguments: `{"limit":10}`, Result: `{"alerts":[]}`}
	timedDiagnostic := diagnostic
	timedDiagnostic.StartedAt, timedDiagnostic.FinishedAt = at, at.Add(time.Millisecond)
	evidence := evidenceFromChat(domain.Chat{Turns: []domain.Turn{{
		Role: "assistant", ToolCalls: []domain.ToolCall{
			timedDiagnostic,
			{Name: "service_replicas_set", Arguments: `{"replicas":3}`, ConfirmedOperation: true},
		},
	}}})
	require.Len(t, evidence.Messages, 1)
	assert.Equal(t, []domain.ToolCall{diagnostic}, evidence.Messages[0].ToolCalls)
}

func TestEvidenceFromChatDoesNotTreatAttemptIDAsDeploymentID(t *testing.T) {
	evidence := evidenceFromChat(domain.Chat{Turns: []domain.Turn{{
		Role: "assistant", Content: "Deployment details", ToolCalls: []domain.ToolCall{{
			Name: "deployment_get", Arguments: `{"id":"deployment-1"}`,
			Result: `{"deployment":{"id":"deployment-1","attempts":[` +
				`{"id":"attempt-2","deployment_id":"deployment-1"}]}}`,
		}},
	}}})

	assert.Equal(t, []string{"deployment-1"}, evidence.KnownIdentifiers.DeploymentIDs)
}

func TestEvidenceFromChatBoundsProviderPayload(t *testing.T) {
	turns := []domain.Turn{{Role: "user", Content: "initial incident report"}}
	for index := 0; index < 30; index++ {
		turns = append(turns, domain.Turn{
			Role: "assistant", Content: strings.Repeat("x", maxEvidenceMessageBytes),
		})
	}
	turns = append(turns, domain.Turn{
		Role: "assistant", Content: "latest evidence " + strings.Repeat("y", maxEvidenceMessageBytes),
	})

	evidence := evidenceFromChat(domain.Chat{Turns: turns})
	encoded, err := json.Marshal(evidence)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(encoded), maxEvidenceBytes)
	assert.True(t, evidence.Truncated)
	assert.Positive(t, evidence.OmittedMessages)
	require.NotEmpty(t, evidence.Messages)
	assert.Equal(t, "initial incident report", evidence.Messages[0].Content)
	assert.Contains(t, evidence.Messages[len(evidence.Messages)-1].Content, "latest evidence")
}

func TestEvidenceFromChatIncludesOnlyPersistedMessageTimes(t *testing.T) {
	createdAt := time.Date(2026, 12, 2, 1, 2, 3, 0, time.FixedZone("test", 3*60*60))
	evidence := evidenceFromChat(domain.Chat{Turns: []domain.Turn{
		{Role: "user", Content: "Legacy message"},
		{Role: "assistant", Content: "Timestamped message", CreatedAt: createdAt},
	}})

	require.Len(t, evidence.Messages, 2)
	assert.Nil(t, evidence.Messages[0].Timestamp)
	require.NotNil(t, evidence.Messages[1].Timestamp)
	assert.Equal(t, createdAt.UTC(), *evidence.Messages[1].Timestamp)
}

func TestProviderGeneratorRepairsInvalidResponseAndReconcilesDossier(t *testing.T) {
	completer := domain.NewMockCompleter(gomock.NewController(t))
	attempt := 0
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Times(2).DoAndReturn(
		func(_ context.Context, request domain.CompletionRequest) (domain.CompletionResponse, error) {
			attempt++
			if attempt == 1 {
				return domain.CompletionResponse{
					Content: `{"title":"","summary":"broken"}`,
					Usage:   domain.TokenUsage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15},
				}, nil
			}
			require.Len(t, request.Messages, 4)
			assert.Contains(t, request.Messages[3].Content, "title is required")
			return domain.CompletionResponse{
				Content: "```json\n" + `{
					"title":"Init job failed","summary":"Migration exited 42","resources":[],
					"impact":"","timeline":[{"at":"2026-12-11 10:00:00Z","description":"Init failed","assumption":false}],
					"root_cause":"Schema mismatch","resolution":"","corrective_actions":[],
					"references":{"alert_ids":[],"deployment_ids":[]},
					"incident_started_at":"unknown","incident_ended_at":null
				}` + "\n```",
				Usage: domain.TokenUsage{InputTokens: 20, OutputTokens: 30, TotalTokens: 50},
			}, nil
		},
	)
	generator := NewProviderGenerator(completer, "qwen", 800, "", "Reply in English.", newTestMarkdownRenderer(t))
	evidence := Evidence{
		Dossier: &incidentdossier.Dossier{
			AlertIDs:      []string{"alert-42"},
			DeploymentIDs: []string{"dep-42"},
			Resources:     []incidentdossier.Resource{{Stack: "testenv-init", Service: "api"}},
		},
	}

	generated, usage, err := generator.Generate(t.Context(), evidence)
	require.NoError(t, err)
	assert.EqualValues(t, 65, usage.TotalTokens)
	assert.Equal(t, "Init job failed", generated.Title)
	assert.Equal(t, []string{"alert-42"}, generated.References.AlertIDs)
	assert.Equal(t, []string{"dep-42"}, generated.References.DeploymentIDs)
	assert.Equal(t, []domain.Resource{{Stack: "testenv-init", Service: "api"}}, generated.Resources)
	require.Len(t, generated.Timeline, 1)
	require.NotNil(t, generated.Timeline[0].At)
	assert.Equal(t, time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC), *generated.Timeline[0].At)
	assert.Nil(t, generated.IncidentStartedAt)
}

func TestEvidenceFromChatPrioritizesDetailCallsOverLargeListDumps(t *testing.T) {
	largeList := `{"services":[{"name":"` + strings.Repeat("a", 28<<10) + `"}]}`
	detailResult := `{"deployment":{"id":"dep-important","error_diagnostic":"MIGRATION_SCHEMA_VERSION_MISMATCH"}}`
	evidence := evidenceFromChat(domain.Chat{Turns: []domain.Turn{{
		Role: "assistant",
		ToolCalls: []domain.ToolCall{
			{Name: "tool_load", Result: `{"loaded":["service_list","deployment_get"]}`},
			{Name: "service_list", Result: largeList},
			{Name: "deployment_get", Arguments: `{"id":"dep-important"}`, Result: detailResult},
		},
	}}})
	require.Len(t, evidence.Messages, 1)
	require.NotEmpty(t, evidence.Messages[0].ToolCalls)
	assert.Equal(t, "deployment_get", evidence.Messages[0].ToolCalls[0].Name)
	assert.Contains(t, evidence.Messages[0].ToolCalls[0].Result, "MIGRATION_SCHEMA_VERSION_MISMATCH")
	for _, call := range evidence.Messages[0].ToolCalls {
		assert.NotEqual(t, "tool_load", call.Name)
	}
}

func TestEvidenceFromChatScopesIdentifiersToFocusedInvestigationTools(t *testing.T) {
	evidence := evidenceFromChat(domain.Chat{Turns: []domain.Turn{{
		Role: "assistant",
		ToolCalls: []domain.ToolCall{
			{
				Name: "alert_list",
				Result: `{"alerts":[` +
					`{"id":"alert-broken","resource_id":"testenv-broken/api","deployment_id":"dep-broken"},` +
					`{"id":"alert-init","resource_id":"testenv-init/api","deployment_id":"dep-init"}` +
					`]}`,
			},
			{
				Name:      "incident_context_get",
				Arguments: `{"alert_id":"alert-init"}`,
				Result: `{"alert_ids":["alert-init"],"deployment_ids":["dep-init"],` +
					`"resources":[{"stack":"testenv-init","service":"api"}]}`,
			},
		},
	}}})

	assert.Equal(t, []string{"alert-init"}, evidence.KnownIdentifiers.AlertIDs)
	assert.Equal(t, []string{"dep-init"}, evidence.KnownIdentifiers.DeploymentIDs)
	assert.Equal(t, []string{"testenv-init"}, evidence.KnownIdentifiers.Stacks)
}

func TestEvidenceFromChatFallsBackToDiscoveryListWhenNoFocusedToolExists(t *testing.T) {
	evidence := evidenceFromChat(domain.Chat{Turns: []domain.Turn{{
		Role: "assistant",
		ToolCalls: []domain.ToolCall{{
			Name:   "alert_list",
			Result: `{"alerts":[{"id":"alert-only","deployment_id":"dep-only"}]}`,
		}},
	}}})

	assert.Equal(t, []string{"alert-only"}, evidence.KnownIdentifiers.AlertIDs)
	assert.Equal(t, []string{"dep-only"}, evidence.KnownIdentifiers.DeploymentIDs)
}

func TestProviderGeneratorDropsFabricatedReferencesAndResources(t *testing.T) {
	completer := domain.NewMockCompleter(gomock.NewController(t))
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(domain.CompletionResponse{
		Content: `{
			"title":"Init failure",
			"summary":"Init job failed with exit 42.",
			"resources":[
				{"stack":"testenv-init","service":"api"},
				{"stack":"ghost-stack","service":"fake-svc"}
			],
			"impact":"Service did not start",
			"timeline":[],
			"root_cause":"MIGRATION_SCHEMA_VERSION_MISMATCH",
			"resolution":"",
			"corrective_actions":[],
			"references":{
				"alert_ids":["alert-fabricated"],
				"deployment_ids":["dep-999"]
			},
			"incident_started_at":null,
			"incident_ended_at":null
		}`,
	}, nil)

	generator := NewProviderGenerator(completer, "qwen", 800, "", "Reply in English.", newTestMarkdownRenderer(t))
	evidence := Evidence{
		Dossier: &incidentdossier.Dossier{
			AlertIDs:      []string{"alert-42"},
			DeploymentIDs: []string{"dep-42"},
			Resources:     []incidentdossier.Resource{{Stack: "testenv-init", Service: "api"}},
		},
		Messages: []EvidenceMessage{{
			Role: "assistant",
			ToolCalls: []domain.ToolCall{{
				// Tool arguments mentioning unconfirmed IDs must NOT verify those entities.
				Name:      "incident_context_get",
				Arguments: `{"alert_id":"alert-fabricated","deployment_id":"dep-999","stack":"ghost-stack","service":"fake-svc"}`,
				Result: `{"alert_ids":["alert-42"],"deployment_ids":["dep-42"],` +
					`"resources":[{"stack":"testenv-init","service":"api"}],` +
					`"completeness":{"missing_alert_ids":["alert-fabricated"],"missing_deployment_ids":["dep-999"]}}`,
			}},
		}},
	}

	generated, _, err := generator.Generate(t.Context(), evidence)
	require.NoError(t, err)
	assert.Equal(t, []string{"alert-42"}, generated.References.AlertIDs)
	assert.Equal(t, []string{"dep-42"}, generated.References.DeploymentIDs)
	assert.Equal(t, []domain.Resource{{Stack: "testenv-init", Service: "api"}}, generated.Resources)
}

func TestProviderGeneratorBoundsEnrichedEvidenceTo96KiBIncludingRepairRetry(t *testing.T) {
	completer := domain.NewMockCompleter(gomock.NewController(t))
	attempt := 0
	var sentPayloads []string

	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Times(2).DoAndReturn(
		func(_ context.Context, request domain.CompletionRequest) (domain.CompletionResponse, error) {
			attempt++
			payload := request.Messages[1].Content
			sentPayloads = append(sentPayloads, payload)
			assert.LessOrEqual(t, len(payload), maxEvidenceBytes, "attempt %d payload exceeded 96 KiB", attempt)

			var decoded Evidence
			require.NoError(t, json.Unmarshal([]byte(payload), &decoded), "payload must remain valid JSON")
			assert.True(t, decoded.Truncated)
			assert.Contains(t, payload, "MIGRATION_SCHEMA_VERSION_MISMATCH")
			assert.Contains(t, payload, "dep-42")
			assert.Contains(t, payload, "alert-42")

			if attempt == 1 {
				return domain.CompletionResponse{Content: `{"title":""}`}, nil
			}
			return domain.CompletionResponse{Content: `{
				"title":"Init job failed","summary":"Schema mismatch","resources":[],
				"impact":"","timeline":[],"root_cause":"MIGRATION_SCHEMA_VERSION_MISMATCH",
				"resolution":"","corrective_actions":[],
				"references":{"alert_ids":[],"deployment_ids":[]},
				"incident_started_at":null,"incident_ended_at":null
			}`}, nil
		},
	)

	// Build history near the 96 KiB boundary plus a large enriched dossier.
	messages := []EvidenceMessage{{Role: "user", Content: "Investigate init job failure"}}
	for i := range 12 {
		messages = append(messages, EvidenceMessage{
			Role:    "assistant",
			Content: strings.Repeat("h", 4096),
			ToolCalls: []domain.ToolCall{{
				Name:   "incident_context_get",
				Result: `{"note":"` + strings.Repeat("d", 4096) + `","index":` + string(rune('0'+i%10)) + `}`,
			}},
		})
	}
	beforeVal := strings.Repeat("a", 512)
	afterVal := strings.Repeat("b", 512)
	largeChanges := make([]deploymentmodel.Change, 0, 50)
	for range 50 {
		largeChanges = append(largeChanges, deploymentmodel.Change{
			ResourceType: "service",
			ResourceName: "api",
			Field:        "environment.LARGE_KEY",
			Before:       &beforeVal,
			After:        &afterVal,
		})
	}
	largeTimeline := make([]deploymenttimeline.TimelineEvent, 0, 24)
	for range 24 {
		largeTimeline = append(largeTimeline, deploymenttimeline.TimelineEvent{
			ID:    "ev",
			Title: "event " + strings.Repeat("t", 1024),
		})
	}
	evidence := Evidence{
		Messages: messages,
		Dossier: &incidentdossier.Dossier{
			AlertIDs:      []string{"alert-42"},
			DeploymentIDs: []string{"dep-42"},
			Resources:     []incidentdossier.Resource{{Stack: "testenv-init", Service: "api"}},
			Alerts: []incidentdossier.AlertEntry{{
				ID:      "alert-42",
				Title:   "Init job failed",
				Message: "MIGRATION_SCHEMA_VERSION_MISMATCH " + strings.Repeat("m", 4096),
			}},
			Deployments: []incidentdossier.DeploymentEntry{{
				ID:              "dep-42",
				Stack:           "testenv-init",
				ErrorCode:       "init_job_failed",
				ErrorDiagnostic: "MIGRATION_SCHEMA_VERSION_MISMATCH: exit 42",
				SemanticChanges: largeChanges,
			}},
			Timelines: []incidentdossier.TimelineSummary{{
				DeploymentID: "dep-42",
				Events:       largeTimeline,
			}},
		},
	}
	require.Greater(t, evidenceJSONSize(evidence), maxEvidenceBytes, "precondition: input must exceed 96 KiB")

	generator := NewProviderGenerator(completer, "qwen", 800, "", "Reply in English.", newTestMarkdownRenderer(t))
	generated, _, err := generator.Generate(t.Context(), evidence)
	require.NoError(t, err)
	assert.Len(t, sentPayloads, 2)
	assert.Equal(t, []string{"alert-42"}, generated.References.AlertIDs)
	assert.Equal(t, []string{"dep-42"}, generated.References.DeploymentIDs)
}

func TestDossierCompactionKeepsNodeJournalEvidenceAndDeduplicatesToolCalls(t *testing.T) {
	var samples []incidentdossier.NodeJournalSample
	for i := range 6 {
		events := make([]incidentdossier.NodeJournalEvent, 0, 12)
		for j := range 12 {
			events = append(events, incidentdossier.NodeJournalEvent{
				ID:          fmt.Sprintf("ev-%d-%d", i, j),
				ObjectType:  "container",
				Action:      "die",
				StackName:   "prod",
				ServiceName: "prod_api",
				Reason:      strings.Repeat("r", 200),
			})
		}
		samples = append(samples, incidentdossier.NodeJournalSample{
			AlertID: fmt.Sprintf("alert-node-%d", i),
			NodeID:  fmt.Sprintf("node-%d", i),
			Status:  incidentdossier.SourceStatusOK,
			Events:  events,
		})
	}

	evidence := boundFinalEvidence(Evidence{
		Dossier: &incidentdossier.Dossier{
			AlertIDs:    []string{"alert-node-0", "alert-node-1", "alert-node-2", "alert-node-3", "alert-node-4", "alert-node-5"},
			NodeJournal: samples,
		},
		Messages: []EvidenceMessage{{Role: "assistant", ToolCalls: []domain.ToolCall{
			{Name: incidentContextToolName, Result: `{"alert_ids":["alert-node-0"],"node_journal":[{"alert_id":"alert-node-0"}]}` + strings.Repeat(" ", 100)},
			{Name: alertListToolName, Result: strings.Repeat("x", maxEvidenceBytes)},
		}}},
	})
	require.True(t, evidence.Truncated)
	require.LessOrEqual(t, evidenceJSONSize(evidence), maxEvidenceBytes)
	require.Len(t, evidence.Messages, 1)
	require.Len(t, evidence.Messages[0].ToolCalls, 2)
	assert.Equal(t, dossierCoveredPlaceholder, evidence.Messages[0].ToolCalls[0].Result)
	assert.Equal(t, dossierCoveredPlaceholder, evidence.Messages[0].ToolCalls[1].Result)
	require.NotNil(t, evidence.Dossier)
	require.Len(t, evidence.Dossier.NodeJournal, 6)
	for i, sample := range evidence.Dossier.NodeJournal {
		assert.Equal(t, fmt.Sprintf("node-%d", i), sample.NodeID)
		assert.NotEmpty(t, sample.Events)
	}
}

func TestNodeJournalResourceReconciliationNormalizesStackService(t *testing.T) {
	evidence := Evidence{
		Dossier: &incidentdossier.Dossier{
			AlertIDs: []string{"alert-node-1"},
			NodeJournal: []incidentdossier.NodeJournalSample{{
				AlertID: "alert-node-1",
				NodeID:  "worker-1",
				Status:  incidentdossier.SourceStatusOK,
				Events: []incidentdossier.NodeJournalEvent{{
					ID:          "exit-1",
					ObjectType:  "container",
					Action:      "die",
					StackName:   "prod",
					ServiceName: "prod_api",
				}},
			}},
		},
	}
	verified := collectVerifiedEvidence(evidence)

	generated := Generated{
		Resources: []domain.Resource{
			{Stack: "prod", Service: "api"},
			{Stack: "prod", Service: "prod_api"},
			{Stack: "other", Service: "fabricated"},
		},
		References: domain.PostmortemReferences{AlertIDs: []string{"alert-node-1"}},
	}
	reconcileWithEvidence(&generated, evidence, verified)
	assert.Equal(t, []domain.Resource{{Stack: "prod", Service: "api"}}, generated.Resources)
	assert.Equal(t, []string{"alert-node-1"}, generated.References.AlertIDs)

	// When the model intentionally leaves resources empty (impact unverified), reconciliation does not inject them.
	unverifiedImpact := Generated{
		References: domain.PostmortemReferences{AlertIDs: []string{"alert-node-1"}},
	}
	reconcileWithEvidence(&unverifiedImpact, evidence, verified)
	assert.Empty(t, unverifiedImpact.Resources)
}
