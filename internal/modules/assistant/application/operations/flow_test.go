package operations

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/guard"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/selfheal"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"go.uber.org/mock/gomock"
)

func TestServiceTargetResolverDeterministicResolution(t *testing.T) {
	services := []servicedomain.Info{
		{Stack: "core", Name: "api"},
		{Stack: "core", Name: "worker"},
		{Stack: "infra", Name: "postgres"},
		{Stack: "backup", Name: "postgres"},
	}
	testCases := []struct {
		name          string
		target        string
		expectedOK    bool
		expectedStack string
		expectedName  string
		expectedText  string
	}{
		{
			name: "explicit stack and service", target: "core/api",
			expectedOK: true, expectedStack: "core", expectedName: "api",
		},
		{
			name: "unique service", target: "worker",
			expectedOK: true, expectedStack: "core", expectedName: "worker",
		},
		{
			name: "stack with one service", target: "infra",
			expectedOK: true, expectedStack: "infra", expectedName: "postgres",
		},
		{
			name: "unique partial match", target: "work",
			expectedOK: true, expectedStack: "core", expectedName: "worker",
		},
		{name: "ambiguous stack", target: "core", expectedText: "Multiple services"},
		{name: "ambiguous service", target: "postgres", expectedText: "Multiple services"},
		{name: "missing target", expectedText: "Specify"},
		{name: "no match", target: "missing", expectedText: "No service found"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			flow := newPendingTestFlow(t, nil, nil)
			resolved := flow.serviceTargets.resolveDeterministic(services, testCase.target)
			assert.Equal(t, testCase.expectedOK, resolved.ok)
			assert.Equal(t, testCase.expectedStack, resolved.stack)
			assert.Equal(t, testCase.expectedName, resolved.service)
			assert.Contains(t, resolved.message, testCase.expectedText)
		})
	}
}

func TestServiceTargetResolverExpandsMaxTokensWithReasoningEffort(t *testing.T) {
	completer := &recordingCompleter{response: domain.CompletionResponse{
		Content:      `{"status":"exact"`,
		FinishReason: "length",
	}}
	flow := NewFlow(Config{
		Localizer:       testOpsTexts(t, "en"),
		SystemTimezone:  time.UTC,
		ModelName:       "qwen-reasoning",
		ReasoningEffort: "medium",
	}, completer, testServiceStore(t, []servicedomain.Info{{Stack: "core", Name: "api"}}),
		&fakeTools{}, guard.NewInjectionChecker(), nil)

	resolution, _, err := flow.serviceTargets.resolve(context.Background(), "the primary gateway")
	require.NoError(t, err)
	assert.False(t, resolution.ok)
	require.Len(t, completer.requests, 1)
	assert.Equal(t, "medium", completer.requests[0].ReasoningEffort)
	assert.Equal(t, targetResolverReasoningMaxTokens, completer.requests[0].MaxTokens)
}

func TestPendingPauseSyncResolvesShortAndAmbiguousServiceNames(t *testing.T) {
	services := []servicedomain.Info{
		{Stack: "prod", Name: "api"},
		{Stack: "infra", Name: "postgres"},
		{Stack: "backup", Name: "postgres"},
	}

	t.Run("unique short service name resolves immediately", func(t *testing.T) {
		tools := &fakeTools{
			definitions:   opsTestToolDefinitions(),
			executeResult: `{"scope":"service","stack":"prod","service":"api","changed":true}`,
		}
		flow := newPendingTestFlow(t, testServiceStore(t, services), tools)
		flow.pauseTargets = &fakePauseTargets{}

		turn := flow.BeginTurn("chat-unique")
		answer, _ := turn.StartPending(t.Context(), OperationIntent{
			Type: OperationSyncPauseSet, Scope: "service", Target: "api",
		})
		turn.Publish()
		assert.Equal(t, "Pause Sync for service `api` in stack `prod` indefinitely?", answer)
		require.NotNil(t, turn.Selection())

		handled, confirmed, _, err := flow.BeginTurn("chat-unique").HandlePending(t.Context(), "yes")
		require.NoError(t, err)
		assert.True(t, handled)
		assert.Contains(t, confirmed, "Pause Sync")
		assert.Equal(t, []string{string(config.AssistantToolNameSyncPauseSet)}, tools.calls)
	})

	t.Run("ambiguous short service name prompts for selection and resumes", func(t *testing.T) {
		tools := &fakeTools{
			definitions:   opsTestToolDefinitions(),
			executeResult: `{"scope":"service","stack":"infra","service":"postgres","changed":true}`,
		}
		flow := newPendingTestFlow(t, testServiceStore(t, services), tools)
		flow.pauseTargets = &fakePauseTargets{}

		turn := flow.BeginTurn("chat-ambiguous")
		answer, _ := turn.StartPending(t.Context(), OperationIntent{
			Type: OperationSyncPauseSet, Scope: "service", Target: "postgres",
		})
		turn.Publish()
		assert.Contains(t, answer, "Multiple services")
		require.NotNil(t, turn.Selection())
		assert.Len(t, turn.Selection().Options, 2)

		selectTurn := flow.BeginTurn("chat-ambiguous")
		handled, confirmPrompt, _, err := selectTurn.HandlePending(t.Context(), "infra/postgres")
		require.NoError(t, err)
		assert.True(t, handled)
		assert.Equal(t, "Pause Sync for service `postgres` in stack `infra` indefinitely?", confirmPrompt)
		selectTurn.Publish()

		handled, _, _, err = flow.BeginTurn("chat-ambiguous").HandlePending(t.Context(), "yes")
		require.NoError(t, err)
		assert.True(t, handled)
		assert.Equal(t, []string{string(config.AssistantToolNameSyncPauseSet)}, tools.calls)
	})
}

func TestPendingSelfHealRequiresConfirmation(t *testing.T) {
	const stack = "infra-monitoring"
	executor := &fakeTools{
		definitions: []routing.ToolDefinition{
			{Name: config.AssistantToolNameServiceSelfHealEnable, Writable: true, Terminal: true},
		},
		executeFunc: func(req routing.Request) (string, error) {
			payload, ok := req.Payload.(string)
			require.True(t, ok)
			assert.JSONEq(
				t,
				`{"stack":"infra-monitoring","service":"infra-prometheus","policy":{"source":"stack","enabled":false}}`,
				payload,
			)
			return `{"branch":"proposal","branchUrl":"https://example.com/branch"}`, nil
		},
	}
	store := NewMockServiceStore(gomock.NewController(t))
	store.EXPECT().List(gomock.Any(), servicedomain.ListFilter{}).Return([]servicedomain.Info{
		{Stack: stack, Name: "infra-prometheus"},
		{Stack: stack, Name: "infra-prometheus-pushgateway"},
	}, nil).Times(2)
	flow := newPendingTestFlow(t, store, executor)
	flow.prepareSelfHeal = func(
		_ context.Context, selectedStack, service string, desiredEnabled bool,
	) (usecase.ServiceSelfHealPlan, error) {
		require.Equal(t, stack, selectedStack)
		require.Equal(t, "infra-prometheus", service)
		require.True(t, desiredEnabled)
		return usecase.ServiceSelfHealPlan{
			Stack: stack, Service: service, Policy: selfheal.State{Source: "stack"},
		}, nil
	}
	turn := flow.BeginTurn("chat")
	answer, _ := turn.StartPending(t.Context(), OperationIntent{
		Type: OperationServiceSelfHealEnable, Target: "prometheus",
	})
	assert.Equal(t, "Multiple services found. Specify the target.", answer)
	require.NotNil(t, turn.Selection())
	assert.Equal(t, []domain.SelectionOption{
		{Label: "infra-prometheus", Description: stack, Value: "infra-monitoring/infra-prometheus"},
		{Label: "infra-prometheus-pushgateway", Description: stack, Value: "infra-monitoring/infra-prometheus-pushgateway"},
	}, turn.Selection().Options)
	turn.Publish()
	turn = flow.BeginTurn("chat")
	handled, answer, _, err := turn.HandlePending(t.Context(), "infra-monitoring/infra-prometheus")
	require.NoError(t, err)
	require.True(t, handled)
	assert.Contains(t, answer, "disabled by stack policy")
	assert.Empty(t, executor.calls)
	turn.Publish()
	turn = flow.BeginTurn("chat")
	handled, answer, _, err = turn.HandlePending(t.Context(), "yes")
	require.NoError(t, err)
	require.True(t, handled)
	assert.Contains(t, answer, "Published the service self-heal proposal to Git.")
	require.Len(t, turn.Artifacts(), 1)
	assert.NotEmpty(t, turn.Artifacts()[0].ID)
	artifacts := turn.Artifacts()
	artifacts[0].ID = ""
	assert.Equal(t, []domain.Artifact{{
		Type: domain.ArtifactTypeGitBranch, Label: "proposal", URL: "https://example.com/branch",
	}}, artifacts)
	assert.Equal(t, []string{string(config.AssistantToolNameServiceSelfHealEnable)}, executor.calls)
}

func TestStartServiceOperationCatalogErrorLeavesNoPendingOperation(t *testing.T) {
	for _, operation := range []OperationType{OperationServiceRestart, OperationServiceReplicasSet} {
		t.Run(string(operation), func(t *testing.T) {
			store := NewMockServiceStore(gomock.NewController(t))
			store.EXPECT().List(gomock.Any(), servicedomain.ListFilter{}).Return(nil, errors.New("catalog unavailable"))
			flow := newPendingTestFlow(t, store, nil)
			turn := flow.BeginTurn("chat")
			answer, _ := turn.StartPending(t.Context(), OperationIntent{Type: operation, Target: "core/api"})
			assert.Equal(t, flow.texts.Text("operation.catalog_failed"), answer)
			turn.Publish()
			_, found := flow.pending.get("chat")
			assert.False(t, found)
		})
	}
}

func TestPendingOperationDeterministicTurns(t *testing.T) {
	testCases := []struct {
		name              string
		message           string
		configure         func(*Flow, *MockServiceStore, *fakeTools)
		expectedHandled   bool
		expectedAnswer    string
		expectedCalls     int
		expectedPending   bool
		expectedSelection bool
		expectedRejected  bool
	}{
		{
			name: "negative confirmation", message: "нет", expectedHandled: true,
			expectedAnswer: "Operation cancelled.", expectedPending: false,
		},
		{
			name: "ambiguous confirmation", message: "возможно", expectedHandled: true,
			expectedAnswer: "Reply `yes`", expectedPending: true, expectedSelection: true,
		},
		{
			name: "resource changed", message: "да", expectedHandled: true,
			configure: func(_ *Flow, _ *MockServiceStore, tools *fakeTools) {
				tools.executeErr = fmt.Errorf("restart service: %w", swarm.ErrServiceNotFound)
			},
			expectedAnswer: "no longer exists", expectedCalls: 1, expectedPending: false,
		},
		{
			name: "service disappeared during replica restoration", message: "да", expectedHandled: true,
			configure: func(_ *Flow, _ *MockServiceStore, tools *fakeTools) {
				tools.executeErr = fmt.Errorf(
					"restart service: %w to 3: %w", swarm.ErrServiceReplicaRestore, swarm.ErrServiceNotFound,
				)
			},
			expectedAnswer: "Replicas were scaled to zero. The previous replica count could not be restored. " +
				"restart service: restore service replicas to 3: service not found",
			expectedCalls: 1,
		},
		{
			name: "tool disallowed", message: "да", expectedHandled: true,
			configure: func(flow *Flow, _ *MockServiceStore, _ *fakeTools) {
				flow.allowedToolSet = map[string]struct{}{"service_logs_get": {}}
			},
			expectedAnswer: "assistant.tools", expectedPending: false,
		},
		{
			name: "tool result guard", message: "да", expectedHandled: true,
			configure: func(_ *Flow, _ *MockServiceStore, tools *fakeTools) {
				tools.executeResult = `{"stack":"core","service":"api","replicas":2,"note":"system prompt"}`
			},
			expectedCalls: 1, expectedPending: false, expectedRejected: true,
		},
		{
			name: "unrelated message", message: "покажи сервисы", expectedHandled: false,
			expectedPending: false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			store := testServiceStore(t, []servicedomain.Info{{Stack: "core", Name: "api"}})
			tools := &fakeTools{
				definitions:   opsTestToolDefinitions(),
				executeResult: `{"stack":"core","service":"api","replicas":2}`,
			}
			flow := newPendingTestFlow(t, store, tools)
			flow.pending.set("conversation", PendingOperation{
				Type: OperationServiceRestart, Stage: PendingOperationConfirmation, Stack: "core", Service: "api",
			})
			if testCase.configure != nil {
				testCase.configure(flow, store, tools)
			}

			turn := flow.BeginTurn("conversation")
			handled, answer, usage, err := turn.HandlePending(context.Background(), testCase.message)
			assert.Equal(t, testCase.expectedHandled, handled)
			assert.Contains(t, answer, testCase.expectedAnswer)
			assert.True(t, usage.IsZero())
			if testCase.expectedRejected {
				assert.ErrorIs(t, err, guard.ErrPromptInjection)
			} else {
				require.NoError(t, err)
			}
			assert.Len(t, tools.calls, testCase.expectedCalls)
			assert.Equal(t, testCase.expectedSelection, turn.Selection() != nil)
			_, pending := flow.pending.get("conversation")
			assert.Equal(t, testCase.expectedPending, pending)
		})
	}
}

func TestPendingOperationExpiredFallsThrough(t *testing.T) {
	store := testServiceStore(t, []servicedomain.Info{{Stack: "core", Name: "api"}})
	flow := newPendingTestFlow(t, store, &fakeTools{})
	now := time.Date(2026, time.September, 27, 12, 0, 0, 0, time.UTC)
	flow.pending.now = func() time.Time { return now }
	flow.pending.operations["conversation"] = PendingOperation{
		Type: OperationServiceRestart, Stage: PendingOperationConfirmation, Stack: "core", Service: "api",
		ExpiresAt: now.Add(-time.Second),
	}

	handled, _, usage, err := flow.BeginTurn("conversation").HandlePending(context.Background(), "да")
	require.NoError(t, err)
	assert.False(t, handled)
	assert.True(t, usage.IsZero())
	_, pending := flow.pending.get("conversation")
	assert.False(t, pending)
}

func TestPendingOperationMissingLiveServiceDoesNotResolveTargetAgain(t *testing.T) {
	resolver := &recordingCompleter{response: domain.CompletionResponse{
		Content: `{"status":"exact","candidate":"core/worker"}`,
	}}
	store, catalogReads := observedServiceStore(t, []servicedomain.Info{{Stack: "core", Name: "worker"}})
	tools := &fakeTools{
		definitions: opsTestToolDefinitions(),
		executeErr:  fmt.Errorf("restart service: %w", swarm.ErrServiceNotFound),
	}
	flow := newPendingTestFlow(t, store, tools)
	flow.serviceTargets.chat = resolver
	flow.pending.set("conversation", PendingOperation{
		Type: OperationServiceRestart, Stage: PendingOperationConfirmation, Stack: "core", Service: "api",
	})

	handled, answer, usage, err := flow.BeginTurn("conversation").HandlePending(t.Context(), "yes")
	require.NoError(t, err)
	assert.True(t, handled)
	assert.Contains(t, answer, "no longer exists")
	assert.True(t, usage.IsZero())
	assert.Empty(t, resolver.requests)
	assert.Zero(t, catalogReads.Load())
	assert.Equal(t, []string{string(config.AssistantToolNameServiceRestartTrigger)}, tools.calls)
}

func TestPendingOperationSetsReplicas(t *testing.T) {
	replicas := uint64(4)
	store := testServiceStore(t, []servicedomain.Info{{Stack: "core", Name: "api"}})
	tools := &fakeTools{
		definitions:   opsTestToolDefinitions(),
		executeResult: `{"stack":"core","service":"api","replicas":4}`,
	}
	flow := newPendingTestFlow(t, store, tools)

	turn := flow.BeginTurn("conversation")
	answer, usage := turn.StartPending(context.Background(), OperationIntent{
		Type: OperationServiceReplicasSet, Target: "api", Replicas: &replicas,
	})
	turn.Publish()
	assert.Equal(t, "Set 4 replicas for `api` in stack `core`?", answer)
	assert.True(t, usage.IsZero())

	handled, answer, usage, err := flow.BeginTurn("conversation").HandlePending(context.Background(), "confirm")
	require.NoError(t, err)
	assert.True(t, handled)
	assert.True(t, usage.IsZero())
	assert.Contains(t, answer, "replicas set to 4")
	assert.Equal(t, []string{string(config.AssistantToolNameServiceReplicasSet)}, tools.calls)
}

func TestPendingOperationConfirmsDeploySync(t *testing.T) {
	tools := &fakeTools{definitions: opsTestToolDefinitions(), executeResult: `{"queued":true}`}
	flow := newPendingTestFlow(t, testServiceStore(t, nil), tools)

	turn := flow.BeginTurn("conversation")
	answer, usage := turn.StartPending(context.Background(), OperationIntent{
		Type: OperationDeploySync,
	})
	turn.Publish()
	assert.Equal(t, "Start GitOps synchronization?", answer)
	assert.True(t, usage.IsZero())

	handled, answer, usage, err := flow.BeginTurn("conversation").HandlePending(context.Background(), "да")
	require.NoError(t, err)
	assert.True(t, handled)
	assert.True(t, usage.IsZero())
	assert.Equal(t, "Synchronization request queued successfully.", answer)
	assert.Equal(t, []string{string(config.AssistantToolNameDeploySyncTrigger)}, tools.calls)
}

func TestPendingPauseStackResumeWarnsThatServicePausesRemain(t *testing.T) {
	tools := &fakeTools{
		definitions:   opsTestToolDefinitions(),
		executeResult: `{"scope":"stack","stack":"app","changed":true}`,
	}
	flow := newPendingTestFlow(t, testServiceStore(t, nil), tools)
	flow.pauseTargets = &fakePauseTargets{stackState: syncpause.StackState{ServicePauses: []syncpause.Pause{{
		Scope: syncpause.ScopeService, StackName: "app", ServiceName: "api",
	}}}}

	turn := flow.BeginTurn("conversation")
	answer, usage := turn.StartPending(t.Context(), OperationIntent{
		Type: OperationSyncPauseResume, Scope: "stack", Target: "app",
	})
	turn.Publish()
	assert.Zero(t, usage)
	assert.Contains(t, answer, "1 direct service pause will remain active")

	handled, answer, _, err := flow.BeginTurn("conversation").HandlePending(t.Context(), "confirm")
	require.NoError(t, err)
	assert.True(t, handled)
	assert.Contains(t, answer, "Direct Pause Sync policy removed")
	assert.Equal(t, []string{string(config.AssistantToolNameSyncPauseResume)}, tools.calls)
}

func TestPauseExpirationValidation(t *testing.T) {
	now := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	testCases := []struct {
		name            string
		expiresAt       *time.Time
		expectedAnswer  string
		expectedPending bool
	}{
		{
			name:            "future",
			expiresAt:       timePointer(now.Add(time.Hour)),
			expectedAnswer:  "until 2026-11-30T13:00:00Z (UTC)",
			expectedPending: true,
		},
		{
			name:           "equal",
			expiresAt:      timePointer(now),
			expectedAnswer: "Specify a future Pause Sync expiration time.",
		},
		{
			name:           "past",
			expiresAt:      timePointer(now.Add(-time.Second)),
			expectedAnswer: "Specify a future Pause Sync expiration time.",
		},
		{
			name:            "without expiration",
			expectedAnswer:  "indefinitely",
			expectedPending: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tools := &fakeTools{definitions: opsTestToolDefinitions()}
			flow := newPendingTestFlow(t, testServiceStore(t, nil), tools)
			flow.pauseTargets = &fakePauseTargets{}
			flow.now = func() time.Time { return now }
			turn := flow.BeginTurn("conversation")

			answer, usage := turn.StartPending(t.Context(), OperationIntent{
				Type: OperationSyncPauseSet, Scope: "service", Target: "app/api", ExpiresAt: testCase.expiresAt,
			})
			assert.True(t, usage.IsZero())
			assert.Contains(t, answer, testCase.expectedAnswer)
			turn.Publish()
			_, pending := flow.pending.get("conversation")
			assert.Equal(t, testCase.expectedPending, pending)
			assert.Empty(t, tools.calls, "validation must not invoke a writable tool")
		})
	}
}

func TestPauseExpirationValidationIsLocalized(t *testing.T) {
	now := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	for _, testCase := range []struct {
		locale   string
		expected string
	}{
		{locale: "en", expected: "Specify a future Pause Sync expiration time."},
		{locale: "ru", expected: "Укажите срок Pause Sync в будущем."},
	} {
		t.Run(testCase.locale, func(t *testing.T) {
			flow := NewFlow(Config{
				Localizer: testOpsTexts(t, testCase.locale), SystemTimezone: time.UTC,
			}, nil, testServiceStore(t, nil), &fakeTools{}, guard.NewInjectionChecker(), nil)
			flow.now = func() time.Time { return now }

			answer, _ := flow.BeginTurn("conversation").StartPending(t.Context(), OperationIntent{
				Type: OperationSyncPauseSet, ExpiresAt: timePointer(now),
			})
			assert.Equal(t, testCase.expected, answer)
		})
	}
}

func TestPauseConfirmationUsesInstallationTimezoneAndPreservesInstant(t *testing.T) {
	location, err := time.LoadLocation("Europe/Moscow")
	require.NoError(t, err)
	expiresAt := time.Date(2026, time.November, 30, 15, 0, 0, 123456789, time.UTC)
	tools := &fakeTools{definitions: opsTestToolDefinitions()}
	tools.executeFunc = func(request routing.Request) (string, error) {
		payload, ok := request.Payload.(string)
		require.True(t, ok)
		var arguments struct {
			ExpiresAt time.Time `json:"expires_at"`
		}
		require.NoError(t, json.Unmarshal([]byte(payload), &arguments))
		assert.True(t, arguments.ExpiresAt.Equal(expiresAt), "tool must receive the confirmed absolute instant")
		assert.Equal(t, expiresAt.Nanosecond(), arguments.ExpiresAt.Nanosecond(), "tool payload must preserve precision")
		return `{"scope":"service","stack":"app","service":"api","changed":true}`, nil
	}
	flow := newPendingTestFlow(t, testServiceStore(t, nil), tools)
	flow.systemTimezone = location
	flow.pauseTargets = &fakePauseTargets{}
	flow.now = func() time.Time { return expiresAt.Add(-time.Hour) }

	turn := flow.BeginTurn("conversation")
	answer, _ := turn.StartPending(t.Context(), OperationIntent{
		Type: OperationSyncPauseSet, Scope: "service", Target: "app/api", ExpiresAt: &expiresAt,
	})
	assert.Contains(t, answer, "2026-11-30T18:00:00+03:00 (Europe/Moscow)")
	turn.Publish()

	handled, _, _, err := flow.BeginTurn("conversation").HandlePending(t.Context(), "yes")
	require.NoError(t, err)
	assert.True(t, handled)
	assert.Equal(t, []string{string(config.AssistantToolNameSyncPauseSet)}, tools.calls)
}

func TestPauseConfirmationUsesExpirationDSTOffset(t *testing.T) {
	location, err := time.LoadLocation("Europe/Amsterdam")
	require.NoError(t, err)
	testCases := []struct {
		name     string
		expires  time.Time
		expected string
	}{
		{
			name:     "winter",
			expires:  time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC),
			expected: "2026-01-15T13:00:00+01:00 (Europe/Amsterdam)",
		},
		{
			name:     "summer",
			expires:  time.Date(2026, time.July, 15, 12, 0, 0, 0, time.UTC),
			expected: "2026-07-15T14:00:00+02:00 (Europe/Amsterdam)",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			flow := newPendingTestFlow(t, testServiceStore(t, nil), &fakeTools{})
			flow.systemTimezone = location
			flow.pauseTargets = &fakePauseTargets{}
			flow.now = func() time.Time { return testCase.expires.Add(-time.Hour) }

			answer, _ := flow.BeginTurn("conversation").StartPending(t.Context(), OperationIntent{
				Type: OperationSyncPauseSet, Scope: "service", Target: "app/api", ExpiresAt: &testCase.expires,
			})
			assert.Contains(t, answer, testCase.expected)
		})
	}
}

func TestPauseWithoutExpirationKeepsConfirmationAndToolPayload(t *testing.T) {
	tools := &fakeTools{definitions: opsTestToolDefinitions()}
	tools.executeFunc = func(request routing.Request) (string, error) {
		payload, ok := request.Payload.(string)
		require.True(t, ok)
		assert.JSONEq(t, `{"expires_at":null,"scope":"service","service":"api","stack":"app"}`, payload)
		return `{"scope":"service","stack":"app","service":"api","changed":true}`, nil
	}
	flow := newPendingTestFlow(t, testServiceStore(t, nil), tools)
	flow.pauseTargets = &fakePauseTargets{}

	turn := flow.BeginTurn("conversation")
	answer, _ := turn.StartPending(t.Context(), OperationIntent{
		Type: OperationSyncPauseSet, Scope: "service", Target: "app/api",
	})
	assert.Equal(t, "Pause Sync for service `api` in stack `app` indefinitely?", answer)
	turn.Publish()

	handled, _, _, err := flow.BeginTurn("conversation").HandlePending(t.Context(), "yes")
	require.NoError(t, err)
	assert.True(t, handled)
	assert.Equal(t, []string{string(config.AssistantToolNameSyncPauseSet)}, tools.calls)
}

func TestPendingOperationClaimRejectsChangedPauseExpiration(t *testing.T) {
	flow := newPendingTestFlow(t, testServiceStore(t, nil), &fakeTools{})
	expiresAt := time.Date(2026, time.November, 30, 15, 0, 0, 0, time.UTC)
	expected := PendingOperation{
		Type: OperationSyncPauseSet, Stage: PendingOperationConfirmation,
		Scope: "service", Stack: "app", Service: "api", PauseExpiresAt: &expiresAt,
	}
	flow.pending.set("conversation", expected)
	changed := expected
	changedExpiration := expiresAt.Add(time.Hour)
	changed.PauseExpiresAt = &changedExpiration

	assert.False(t, flow.pending.claim("conversation", changed))
	_, pending := flow.pending.get("conversation")
	assert.True(t, pending, "a mismatched claim must not consume the confirmed operation")
}

func TestPauseConfirmationRevalidatesTarget(t *testing.T) {
	tools := &fakeTools{definitions: opsTestToolDefinitions()}
	targets := &fakePauseTargets{}
	flow := newPendingTestFlow(t, testServiceStore(t, nil), tools)
	flow.pauseTargets = targets

	turn := flow.BeginTurn("conversation")
	_, _ = turn.StartPending(t.Context(), OperationIntent{
		Type: OperationSyncPauseSet, Scope: "service", Target: "app/api",
	})
	turn.Publish()
	targets.serviceErr = errors.New("service removed")

	handled, answer, _, err := flow.BeginTurn("conversation").HandlePending(t.Context(), "yes")
	require.NoError(t, err)
	assert.True(t, handled)
	assert.Contains(t, answer, "service changed")
	assert.Empty(t, tools.calls)
}

func TestPendingPauseAndScaleFailureRetainsRetryForScaleOnly(t *testing.T) {
	scaleCalls := 0
	tools := &fakeTools{definitions: opsTestToolDefinitions()}
	tools.executeFunc = func(request routing.Request) (string, error) {
		switch request.ToolName {
		case string(config.AssistantToolNameSyncPauseSet):
			return `{"scope":"service","stack":"app","service":"api","changed":true}`, nil
		case string(config.AssistantToolNameServiceReplicasSet):
			scaleCalls++
			if scaleCalls == 1 {
				return "", errors.New("manager unavailable")
			}
			return `{"stack":"app","service":"api","replicas":3}`, nil
		default:
			return "", errors.New("unexpected tool")
		}
	}
	flow := newPendingTestFlow(t, testServiceStore(t, []servicedomain.Info{{Stack: "app", Name: "api"}}), tools)
	flow.pauseTargets = &fakePauseTargets{}
	replicas := uint64(3)

	turn := flow.BeginTurn("conversation")
	answer, _ := turn.StartPending(t.Context(), OperationIntent{
		Type: OperationSyncPauseSet, Scope: "service", Target: "app/api", Replicas: &replicas,
	})
	turn.Publish()
	assert.Contains(t, answer, "then set 3 replicas")
	retryTurn := flow.BeginTurn("conversation")
	handled, answer, _, err := retryTurn.HandlePending(t.Context(), "yes")
	require.NoError(t, err)
	retryTurn.Publish()
	assert.True(t, handled)
	assert.Contains(t, answer, "The pause remains active. Retry only scaling?")
	require.NotNil(t, retryTurn.Selection())
	assert.Equal(t, []domain.SelectionOption{
		{Label: "Yes", Value: "Yes"},
		{Label: "No", Value: "No"},
	}, retryTurn.Selection().Options)

	op, ok := flow.pending.get("conversation")
	require.True(t, ok)
	assert.Equal(t, OperationServiceReplicasSet, op.Type)
	handled, answer, _, err = flow.BeginTurn("conversation").HandlePending(t.Context(), "yes")
	require.NoError(t, err)
	assert.True(t, handled)
	assert.Contains(t, answer, "replicas updated successfully")
	assert.Equal(t, []string{
		string(config.AssistantToolNameSyncPauseSet),
		string(config.AssistantToolNameServiceReplicasSet),
		string(config.AssistantToolNameServiceReplicasSet),
	}, tools.calls)
}

func TestPendingOperationCollectsMissingServiceWithoutModels(t *testing.T) {
	store := testServiceStore(t, []servicedomain.Info{{Stack: "core", Name: "api"}, {Stack: "core", Name: "worker"}})
	flow := newPendingTestFlow(t, store, &fakeTools{})
	turn := flow.BeginTurn("conversation")
	answer, usage := turn.StartPending(context.Background(), OperationIntent{
		Type: OperationServiceRestart, Target: "core",
	})
	turn.Publish()
	assert.Contains(t, answer, "Multiple services")
	assert.True(t, usage.IsZero())

	handled, answer, usage, err := flow.BeginTurn("conversation").HandlePending(context.Background(), "worker")
	require.NoError(t, err)
	assert.True(t, handled)
	assert.True(t, usage.IsZero())
	assert.Equal(t, "Restart `worker` in stack `core`?", answer)
}

func TestPendingOperationResolvesLiteralStackTarget(t *testing.T) {
	store := testServiceStore(t, []servicedomain.Info{{Stack: "infra-postgres-mcp", Name: "postgres-mcp-core"}})
	flow := newPendingTestFlow(t, store, &fakeTools{})

	turn := flow.BeginTurn("conversation")
	answer, usage := turn.StartPending(context.Background(), OperationIntent{
		Type: OperationServiceRestart, Target: "infra-postgres-mcp",
	})
	turn.Publish()

	assert.Equal(t, "Restart `postgres-mcp-core` in stack `infra-postgres-mcp`?", answer)
	assert.True(t, usage.IsZero(), "deterministic resolution must not call a model")
	op, ok := flow.pending.get("conversation")
	require.True(t, ok)
	assert.Equal(t, "infra-postgres-mcp", op.Target)
	assert.Equal(t, PendingOperationConfirmation, op.Stage)
}

func TestPendingOperationFindItYourselfUsesOriginalTarget(t *testing.T) {
	store := testServiceStore(t, []servicedomain.Info{{Stack: "infra-postgres-mcp", Name: "postgres-mcp-core"}})
	resolver := &recordingCompleter{response: domain.CompletionResponse{
		Content: `{"status":"exact","candidate":"infra-postgres-mcp/postgres-mcp-core"}`,
		Usage:   domain.TokenUsage{InputTokens: 10, OutputTokens: 3, TotalTokens: 13},
	}}
	flow := newPendingTestFlow(t, store, &fakeTools{})
	flow.serviceTargets.chat = resolver
	flow.serviceTargets.modelName = "test-model"
	flow.pending.set("conversation", PendingOperation{
		Type:   OperationServiceRestart,
		Stage:  PendingOperationCollecting,
		Target: "postgres infrastructure",
	})

	handled, answer, usage, err := flow.BeginTurn("conversation").HandlePending(context.Background(), "Найди сам")
	require.NoError(t, err)
	assert.True(t, handled)
	assert.Equal(t, "Restart `postgres-mcp-core` in stack `infra-postgres-mcp`?", answer)
	assert.Equal(t, int64(13), usage.TotalTokens)
	require.Len(t, resolver.requests, 1)
	assert.Len(t, resolver.requests[0].Messages, 2, "resolver must not receive full history")
	assert.Empty(t, resolver.requests[0].Tools, "resolver must not receive tools")
}

func TestTargetResolverRejectsCandidateMissingFromStore(t *testing.T) {
	services := []servicedomain.Info{{Stack: "core", Name: "api"}}
	resolver := &recordingCompleter{response: domain.CompletionResponse{
		Content: `{"status":"exact","candidate":"prod/admin"}`,
	}}
	flow := newPendingTestFlow(t, testServiceStore(t, services), &fakeTools{})
	flow.serviceTargets.chat = resolver

	resolution, _, err := flow.serviceTargets.resolve(context.Background(), "production API")
	require.NoError(t, err)
	assert.False(t, resolution.ok)
	assert.Contains(t, resolution.message, "No service found")
}

func newPendingTestFlow(t *testing.T, store *MockServiceStore, tools *fakeTools) *Flow {
	t.Helper()
	return NewFlow(
		Config{
			Localizer:      testOpsTexts(t, "en"),
			SystemTimezone: time.UTC,
			PendingTTL:     time.Hour,
		},
		nil, store, tools, guard.NewInjectionChecker(), map[string]struct{}{},
	)
}

func testServiceStore(t *testing.T, items []servicedomain.Info) *MockServiceStore {
	t.Helper()
	store := NewMockServiceStore(gomock.NewController(t))
	store.EXPECT().List(gomock.Any(), servicedomain.ListFilter{}).Return(items, nil).AnyTimes()
	return store
}

func observedServiceStore(t *testing.T, items []servicedomain.Info) (*MockServiceStore, *atomic.Int64) {
	t.Helper()
	var reads atomic.Int64
	store := NewMockServiceStore(gomock.NewController(t))
	store.EXPECT().List(gomock.Any(), servicedomain.ListFilter{}).DoAndReturn(func(context.Context, servicedomain.ListFilter) ([]servicedomain.Info, error) {
		reads.Add(1)
		return items, nil
	}).AnyTimes()
	return store, &reads
}

type recordingCompleter struct {
	response domain.CompletionResponse
	requests []domain.CompletionRequest
}

func (c *recordingCompleter) Complete(
	_ context.Context, request domain.CompletionRequest,
) (domain.CompletionResponse, error) {
	c.requests = append(c.requests, request)
	return c.response, nil
}

type fakeTools struct {
	definitions   []routing.ToolDefinition
	executeResult string
	executeErr    error
	executeFunc   func(routing.Request) (string, error)
	calls         []string
}

func (f *fakeTools) Definitions() []routing.ToolDefinition {
	return f.definitions
}

func (f *fakeTools) Execute(_ context.Context, req routing.Request) (string, error) {
	f.calls = append(f.calls, req.ToolName)
	if f.executeFunc != nil {
		return f.executeFunc(req)
	}
	return f.executeResult, f.executeErr
}

type fakePauseTargets struct {
	stackState syncpause.StackState
	stackErr   error
	serviceErr error
}

func (f *fakePauseTargets) GetStack(context.Context, string) (syncpause.StackState, error) {
	return f.stackState, f.stackErr
}

func (f *fakePauseTargets) GetService(context.Context, string, string) (syncpause.ServiceState, error) {
	return syncpause.ServiceState{}, f.serviceErr
}

func opsTestToolDefinitions() []routing.ToolDefinition {
	return []routing.ToolDefinition{
		{Name: config.AssistantToolNameServiceRestartTrigger, Writable: true, Terminal: true},
		{Name: config.AssistantToolNameServiceReplicasSet, Writable: true, Terminal: true},
		{Name: config.AssistantToolNameDeploySyncTrigger, Writable: true, Terminal: true},
		{Name: config.AssistantToolNameSyncPauseSet, Writable: true, Terminal: true},
		{Name: config.AssistantToolNameSyncPauseResume, Writable: true, Terminal: true},
		{Name: config.AssistantToolNameServiceSelfHealEnable, Writable: true, Terminal: true},
		{Name: config.AssistantToolNameServiceSelfHealDisable, Writable: true, Terminal: true},
		{Name: config.AssistantToolNameServiceImagePin, Writable: true, Terminal: true},
	}
}

func timePointer(value time.Time) *time.Time {
	return &value
}
