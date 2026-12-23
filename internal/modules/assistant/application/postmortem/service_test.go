package postmortem_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/postmortem"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestServiceGenerateChecksIncidentInvestigation(t *testing.T) {
	tests := []struct {
		name         string
		investigated bool
		wantError    error
	}{
		{name: "ordinary chat", investigated: false, wantError: domain.ErrIncidentInvestigationRequired},
		{name: "investigated chat", investigated: true},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			db := testutil.OpenSQLite(t)
			history := assistantrepository.NewConversationHistoryRepository(db)
			saveInvestigatedChat(t, history, "chat", testCase.investigated)
			generator := postmortem.NewMockGenerator(gomock.NewController(t))
			if testCase.wantError == nil {
				generator.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(generatedFixture("Incident"), domain.TokenUsage{}, nil)
			}
			service := postmortem.NewService(
				assistantrepository.NewPostmortemRepository(db), history, generator, db, "Postmortem created.",
			)

			result, err := service.Generate(t.Context(), "chat", domain.CurrentInvestigation{})
			if testCase.wantError != nil {
				require.ErrorIs(t, err, testCase.wantError)
				assert.Empty(t, result.Postmortem.ID)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "chat", result.Postmortem.SourceChatID)
			assert.NotEmpty(t, result.Postmortem.ID)
		})
	}
}

func TestServiceGeneratePersistsPostmortemAndArtifactAtomically(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	saveInvestigatedChat(t, history, "chat", true)
	generator := postmortem.NewMockGenerator(gomock.NewController(t))
	generator.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(
		generatedFixture("API outage"), domain.TokenUsage{InputTokens: 10, OutputTokens: 20, TotalTokens: 30}, nil,
	)
	service := postmortem.NewService(
		assistantrepository.NewPostmortemRepository(db), history, generator, db, "Postmortem created.",
	)

	result, err := service.Generate(t.Context(), "chat", domain.CurrentInvestigation{})
	require.NoError(t, err)
	assert.Equal(t, "chat", result.Postmortem.SourceChatID)
	assert.Equal(t, result.Postmortem.ID, result.Artifact.ID)
	assert.Equal(t, domain.ArtifactTypePostmortem, result.Artifact.Type)

	chat, found, err := history.ReadChat(t.Context(), "chat")
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, chat.Turns, 3)
	require.Len(t, chat.Turns[2].Artifacts, 1)
	assert.Equal(t, result.Artifact, chat.Turns[2].Artifacts[0])
	assert.Equal(t, result.AnswerSequence, chat.Turns[2].Sequence)
	require.NotNil(t, chat.Usage)
	assert.EqualValues(t, 30, chat.Usage.TotalTokens)

	loaded, err := service.Get(t.Context(), result.Postmortem.ID)
	require.NoError(t, err)
	assert.Equal(t, result.Postmortem, loaded)
}

func TestServiceRegenerateUpdatesOnePostmortem(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	saveInvestigatedChat(t, history, "chat", true)
	generator := postmortem.NewMockGenerator(gomock.NewController(t))
	generator.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(generatedFixture("First"), domain.TokenUsage{}, nil)
	generator.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(generatedFixture("Updated"), domain.TokenUsage{}, nil)
	service := postmortem.NewService(
		assistantrepository.NewPostmortemRepository(db), history, generator, db, "Postmortem created.",
	)

	first, err := service.Generate(t.Context(), "chat", domain.CurrentInvestigation{})
	require.NoError(t, err)
	second, err := service.Generate(t.Context(), "chat", domain.CurrentInvestigation{})
	require.NoError(t, err)
	assert.Equal(t, first.Postmortem.ID, second.Postmortem.ID)
	assert.Equal(t, first.Postmortem.CreatedAt, second.Postmortem.CreatedAt)
	assert.False(t, second.Postmortem.UpdatedAt.Before(first.Postmortem.UpdatedAt))
	assert.Equal(t, "Updated", second.Postmortem.Title)

	var count int
	require.NoError(t, db.Get(t.Context(), &count,
		"SELECT COUNT(*) FROM assistant_artifacts WHERE type = 'postmortem'"))
	assert.Equal(t, 1, count)
}

func TestServiceGeneratorFailureLeavesNoPartialData(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	saveInvestigatedChat(t, history, "chat", true)
	generator := postmortem.NewMockGenerator(gomock.NewController(t))
	generator.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(postmortem.Generated{}, domain.TokenUsage{}, assert.AnError)
	service := postmortem.NewService(
		assistantrepository.NewPostmortemRepository(db), history, generator, db, "Postmortem created.",
	)

	_, err := service.Generate(t.Context(), "chat", domain.CurrentInvestigation{})
	require.ErrorIs(t, err, assert.AnError)
	assertPostmortemAndTurnCounts(t, db, 0, 2)
}

func TestServiceArtifactFailureRollsBackPostmortem(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	saveInvestigatedChat(t, history, "chat", true)
	_, err := db.Exec(t.Context(), "CREATE TRIGGER reject_postmortem_artifact BEFORE INSERT ON assistant_turns BEGIN SELECT RAISE(ABORT, 'injected artifact failure'); END")
	require.NoError(t, err)
	generator := postmortem.NewMockGenerator(gomock.NewController(t))
	generator.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(generatedFixture("Incident"), domain.TokenUsage{}, nil)
	service := postmortem.NewService(
		assistantrepository.NewPostmortemRepository(db), history, generator, db, "Postmortem created.",
	)

	_, err = service.Generate(t.Context(), "chat", domain.CurrentInvestigation{})
	require.Error(t, err)
	assertPostmortemAndTurnCounts(t, db, 0, 2)
}

func TestServiceSearchFiltersTextResourcesAndLimit(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	repository := assistantrepository.NewPostmortemRepository(db)
	service := postmortem.NewService(
		repository, history, postmortem.NewMockGenerator(gomock.NewController(t)), db, "Postmortem created.",
	)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	items := []domain.Postmortem{
		postmortemFixture("one", "chat-one", "API outage", "network failure", domain.Resource{Stack: "prod", Service: "api"}, base.Add(3*time.Hour)),
		postmortemFixture("two", "chat-two", "Worker latency", "queue latency", domain.Resource{Stack: "prod", Service: "worker"}, base.Add(2*time.Hour)),
		postmortemFixture("three", "chat-three", "API auth", "token error", domain.Resource{Stack: "stage", Service: "api"}, base.Add(time.Hour)),
		postmortemFixture("four", "chat-four", "Падение API", "ошибка сети", domain.Resource{Stack: "stage", Service: "frontend"}, base.Add(30*time.Minute)),
	}
	for _, item := range items {
		saveInvestigatedChat(t, history, item.SourceChatID, true)
		require.NoError(t, db.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repository.Upsert(ctx, item)
			return err
		}))
	}

	textResults, err := service.Search(t.Context(), domain.PostmortemSearchFilter{Query: "QUEUE LATENCY"})
	require.NoError(t, err)
	require.Len(t, textResults, 1)
	assert.Equal(t, "two", textResults[0].ID)

	cyrillicResults, err := service.Search(t.Context(), domain.PostmortemSearchFilter{Query: "падение"})
	require.NoError(t, err)
	require.Len(t, cyrillicResults, 1)
	assert.Equal(t, "four", cyrillicResults[0].ID)

	resourceResults, err := service.Search(t.Context(), domain.PostmortemSearchFilter{Stack: "prod", Service: "api"})
	require.NoError(t, err)
	require.Len(t, resourceResults, 1)
	assert.Equal(t, "one", resourceResults[0].ID)

	limited, err := service.Search(t.Context(), domain.PostmortemSearchFilter{Limit: 2})
	require.NoError(t, err)
	require.Len(t, limited, 2)
	assert.Equal(t, []string{"one", "two"}, []string{limited[0].ID, limited[1].ID})
}

func TestServicePersistsOnlyVerifiedReferencesAndResourcesAndExcludesFabricatedSearchIndex(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	repo := assistantrepository.NewPostmortemRepository(db)

	_, err := history.SaveTurns(t.Context(), "chat-verified", domain.SaveOptions{}, domain.TokenUsage{},
		domain.Turn{Role: "user", Content: "Investigate init job failure"},
		domain.Turn{Role: "assistant", Content: "Checked incident", ToolCalls: []domain.ToolCall{{
			Name: "incident_context_get",
			Result: `{"alert_ids":["alert-42"],"deployment_ids":["dep-42"],` +
				`"resources":[{"stack":"testenv-init","service":"api"}]}`,
		}}},
	)
	require.NoError(t, err)
	require.NoError(t, history.MarkIncidentInvestigation(t.Context(), "chat-verified"))

	ctrl := gomock.NewController(t)
	completer := domain.NewMockCompleter(ctrl)
	completer.EXPECT().Complete(gomock.Any(), gomock.Any()).Return(domain.CompletionResponse{
		Content: `{
			"title":"Init failure",
			"summary":"Init job failed.",
			"resources":[{"stack":"other-stack","service":"foreign-svc"}],
			"impact":"",
			"timeline":[],
			"root_cause":"Schema mismatch",
			"resolution":"",
			"corrective_actions":[],
			"references":{"alert_ids":["alert-999"],"deployment_ids":["dep-999"]},
			"incident_started_at":null,
			"incident_ended_at":null
		}`,
	}, nil)

	renderer, renderErr := postmortem.NewMarkdownRenderer(func(key string) string { return key })
	require.NoError(t, renderErr)
	generator := postmortem.NewProviderGenerator(completer, "qwen", 800, "", "Reply in English.", renderer)
	dossierBuilder := postmortem.NewMockDossierBuilder(ctrl)
	dossierBuilder.EXPECT().Build(gomock.Any(), gomock.Any()).Return(incidentdossier.Dossier{
		AlertIDs:      []string{"alert-42"},
		DeploymentIDs: []string{"dep-42"},
		Resources:     []incidentdossier.Resource{{Stack: "testenv-init", Service: "api"}},
		Alerts:        []incidentdossier.AlertEntry{{ID: "alert-42"}},
	}, nil)

	service := postmortem.NewService(
		repo, history, generator, db, "Postmortem created.", postmortem.WithDossiers(dossierBuilder, true),
	)
	res, err := service.Generate(t.Context(), "chat-verified", domain.CurrentInvestigation{})
	require.NoError(t, err)

	loaded, err := service.Get(t.Context(), res.Postmortem.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"alert-42"}, loaded.References.AlertIDs)
	assert.Equal(t, []string{"dep-42"}, loaded.References.DeploymentIDs)
	assert.Equal(t, []domain.Resource{{Stack: "testenv-init", Service: "api"}}, loaded.Resources)

	foreignMatches, err := service.Search(t.Context(), domain.PostmortemSearchFilter{Stack: "other-stack", Service: "foreign-svc"})
	require.NoError(t, err)
	assert.Empty(t, foreignMatches, "fabricated service must not enter postmortem search index")

	realMatches, err := service.Search(t.Context(), domain.PostmortemSearchFilter{Stack: "testenv-init", Service: "api"})
	require.NoError(t, err)
	require.Len(t, realMatches, 1)
	assert.Equal(t, loaded.ID, realMatches[0].ID)
}

func TestServicePropagatesNodeJournalPolicyToDossierEnrichment(t *testing.T) {
	for _, allowNodeJournal := range []bool{false, true} {
		t.Run(fmt.Sprintf("allow=%t", allowNodeJournal), func(t *testing.T) {
			db := testutil.OpenSQLite(t)
			history := assistantrepository.NewConversationHistoryRepository(db)
			repo := assistantrepository.NewPostmortemRepository(db)

			// Chat only called alert_list (no incident_context_get); dossier enrichment must still populate node_journal.
			_, err := history.SaveTurns(t.Context(), "chat-node-alert-list", domain.SaveOptions{}, domain.TokenUsage{},
				domain.Turn{Role: "user", Content: "Investigate node disconnect"},
				domain.Turn{Role: "assistant", Content: "Listed alerts", ToolCalls: []domain.ToolCall{{
					Name:   "alert_list",
					Result: `{"alerts":[{"id":"alert-node-1","kind":"node_disconnected","resource_type":"node","resource_id":"worker-1"}]}`,
				}}},
			)
			require.NoError(t, err)
			require.NoError(t, history.MarkIncidentInvestigation(t.Context(), "chat-node-alert-list"))

			ctrl := gomock.NewController(t)
			dossierBuilder := postmortem.NewMockDossierBuilder(ctrl)
			dossierBuilder.EXPECT().Build(gomock.Any(), incidentdossier.Request{
				AlertIDs:         []string{"alert-node-1"},
				DeploymentIDs:    []string{},
				IncludeTimeline:  true,
				AllowNodeJournal: allowNodeJournal,
			}).Return(incidentdossier.Dossier{
				AlertIDs: []string{"alert-node-1"},
				Alerts:   []incidentdossier.AlertEntry{{ID: "alert-node-1"}},
				NodeJournal: []incidentdossier.NodeJournalSample{{
					AlertID: "alert-node-1",
					NodeID:  "worker-1",
					Status:  incidentdossier.SourceStatusOK,
					Events:  []incidentdossier.NodeJournalEvent{{ID: "ev-1", ObjectType: "container", Action: "die"}},
				}},
			}, nil)

			generator := postmortem.NewMockGenerator(ctrl)
			generator.EXPECT().Generate(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, ev postmortem.Evidence) (postmortem.Generated, domain.TokenUsage, error) {
					require.NotNil(t, ev.Dossier)
					require.Len(t, ev.Dossier.NodeJournal, 1)
					assert.Equal(t, "worker-1", ev.Dossier.NodeJournal[0].NodeID)
					return postmortem.Generated{
						Title:      "Node disconnect",
						Summary:    "Node worker-1 disconnected.",
						References: domain.PostmortemReferences{AlertIDs: []string{"alert-node-1"}},
						Markdown:   "# Node disconnect",
					}, domain.TokenUsage{}, nil
				},
			)

			service := postmortem.NewService(
				repo, history, generator, db, "Postmortem created.", postmortem.WithDossiers(dossierBuilder, allowNodeJournal),
			)
			_, err = service.Generate(t.Context(), "chat-node-alert-list", domain.CurrentInvestigation{})
			require.NoError(t, err)
		})
	}
}

func saveInvestigatedChat(t *testing.T, history *assistantrepository.ConversationHistoryRepository, id string, investigated bool) {
	t.Helper()
	_, err := history.SaveTurns(t.Context(), id, domain.SaveOptions{}, domain.TokenUsage{},
		domain.Turn{Role: "user", Content: "Investigate secret source chat phrase"},
		domain.Turn{Role: "assistant", Content: "Found the cause", ToolCalls: []domain.ToolCall{{
			Name: "alert_get", Arguments: `{"id":"alert-1"}`, Result: `{"deployment_id":"deployment-1"}`,
		}}},
	)
	require.NoError(t, err)
	if investigated {
		require.NoError(t, history.MarkIncidentInvestigation(t.Context(), id))
	}
}

func generatedFixture(title string) postmortem.Generated {
	return postmortem.Generated{
		Title: title, Summary: "Compact summary", Resources: []domain.Resource{{Stack: "prod", Service: "api"}},
		Impact: "Requests failed", Timeline: []domain.TimelineEntry{{Description: "Alert opened"}},
		RootCause: "Network failure", Resolution: "Route restored",
		CorrectiveActions: []domain.CorrectiveAction{{Description: "Add probe", Status: domain.CorrectiveActionStatusPlanned}},
		References:        domain.PostmortemReferences{AlertIDs: []string{"alert-1"}, DeploymentIDs: []string{"deployment-1"}},
		Markdown:          "# " + title,
	}
}

func postmortemFixture(
	id, chatID, title, summary string, resource domain.Resource, createdAt time.Time,
) domain.Postmortem {
	return domain.Postmortem{
		ID: id, SourceChatID: chatID, Title: title, Summary: summary, Resources: []domain.Resource{resource},
		Timeline: []domain.TimelineEntry{}, CorrectiveActions: []domain.CorrectiveAction{},
		References: domain.PostmortemReferences{AlertIDs: []string{}, DeploymentIDs: []string{}}, Markdown: "# " + title,
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}
}

func assertPostmortemAndTurnCounts(t *testing.T, db interface {
	Get(context.Context, any, string, ...any) error
}, postmortems, turns int) {
	t.Helper()
	var postmortemCount, turnCount int
	require.NoError(t, db.Get(t.Context(), &postmortemCount,
		"SELECT COUNT(*) FROM assistant_artifacts WHERE type = 'postmortem'"))
	require.NoError(t, db.Get(t.Context(), &turnCount, "SELECT COUNT(*) FROM assistant_turns"))
	assert.Equal(t, postmortems, postmortemCount)
	assert.Equal(t, turns, turnCount)
}

func TestCancelledRunCannotCommitPostmortem(t *testing.T) {
	db := testutil.OpenSQLite(t)
	history := assistantrepository.NewConversationHistoryRepository(db)
	saveInvestigatedChat(t, history, "chat", true)
	generator := postmortem.NewMockGenerator(gomock.NewController(t))
	generator.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(generatedFixture("Cancelled"), domain.TokenUsage{TotalTokens: 42}, nil)
	service := postmortem.NewService(assistantrepository.NewPostmortemRepository(db), history, generator, db, "Postmortem created.")
	ctx := domain.WithCommitGuard(t.Context(), func() bool { return false })
	result, err := service.Generate(ctx, "chat", domain.CurrentInvestigation{})
	require.ErrorIs(t, err, context.Canceled)
	assert.EqualValues(t, 42, result.UnpersistedUsage.TotalTokens)
	assertPostmortemAndTurnCounts(t, db, 0, 2)
}
