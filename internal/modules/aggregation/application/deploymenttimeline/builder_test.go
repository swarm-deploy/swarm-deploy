package deploymenttimeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	"go.uber.org/mock/gomock"
)

var epoch = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

func at(seconds int) time.Time       { return epoch.Add(time.Duration(seconds) * time.Second) }
func timeRef(seconds int) *time.Time { value := at(seconds); return &value }

func sampleDeployment() deploymentmodel.Deployment {
	return deploymentmodel.Deployment{ID: "deployment", Stack: "prod", Commit: "abc123", Status: deploymentmodel.Succeeded,
		StartedAt: at(1), FinishedAt: timeRef(10), AttemptCount: 1,
		Attempts: []deploymentmodel.Attempt{{ID: "a1", Number: 1, Status: deploymentmodel.Succeeded,
			StartedAt: at(1), FinishedAt: timeRef(10), TargetServices: []string{"api"},
			ApplyStatus: deploymentmodel.StageSucceeded, VerificationStatus: deploymentmodel.StageSucceeded,
		}},
	}
}

func sourceEvent(id, object, action string, second int) clusterdomain.JournalEvent {
	return clusterdomain.JournalEvent{ID: id, StackName: "prod", ServiceName: "prod_api", ObjectType: object,
		Action: action, OccurredAt: at(second), NodeID: "node", TaskID: "task-" + id, Severity: clusterdomain.JournalSeverityInfo}
}

func setupBuilder(t *testing.T, deployment deploymentmodel.Deployment) (*Builder, *MockGitReader, *MockEventReader) {
	t.Helper()
	ctrl := gomock.NewController(t, gomock.WithOverridableExpectations())
	deployments, git, journal := NewMockDeploymentReader(ctrl), NewMockGitReader(ctrl), NewMockEventReader(ctrl)
	deployments.EXPECT().Get(gomock.Any(), "deployment").Return(deployment, nil).AnyTimes()
	git.EXPECT().Commit(gomock.Any(), "abc123").Return(GitCommit{Author: "Artem", AuthorEmail: "a@example.com", Message: "Update api image", Time: at(0)}, nil).AnyTimes()
	return NewBuilder(deployments, git, journal, func() time.Time { return at(20) }), git, journal
}

func TestSuccessfulDeploymentTimeline(t *testing.T) {
	deployment := sampleDeployment()
	deployment.Attempts[0].InitJobs = []deploymentmodel.InitJobExecution{{Ordinal: 1, ServiceName: "api", JobName: "migrate",
		Status: deploymentmodel.InitJobSucceeded, StartedAt: at(2), FinishedAt: at(3), Logs: []byte("SECRET=hidden")}}
	builder, _, journal := setupBuilder(t, deployment)
	journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, query clusterdomain.JournalQuery) (clusterdomain.JournalEventPage, error) {
		assert.Equal(t, at(1), query.From)
		require.NotNil(t, query.To)
		assert.Equal(t, at(10), *query.To)
		assert.True(t, query.Ascending)
		assert.Equal(t, []string{"prod"}, query.StackNames)
		assert.Equal(t, []string{"prod_api"}, query.ServiceNames)
		return clusterdomain.JournalEventPage{Events: []clusterdomain.JournalEvent{
			sourceEvent("2", "container", "start", 6), sourceEvent("1", "task", "create", 4),
		}}, nil
	})
	result, err := builder.Build(t.Context(), "deployment")
	require.NoError(t, err)
	assert.Equal(t, deployment.ID, result.Deployment.ID)
	assert.Equal(t, []EventKind{CommitCreated, AttemptStarted, InitJobStarted, InitJobSucceeded, TaskCreated, ContainerStarted, AttemptSucceeded}, kinds(result.Events))
	assert.Equal(t, &Actor{Name: "Artem", Email: "a@example.com"}, result.Events[0].Actor)
	assert.Equal(t, &CommitRef{Hash: "abc123", Message: "Update api image"}, result.Events[0].Commit)
	assert.Equal(t, at(0), result.Events[0].OccurredAt)
	assert.Equal(t, Completeness{CommitResolved: true, JournalAvailable: true}, result.Completeness)
	encoded, encodeErr := json.Marshal(result)
	require.NoError(t, encodeErr)
	assert.NotContains(t, string(encoded), "hidden")
	// A final stage status supplies no timestamp and must not generate fake stage events.
	assert.NotContains(t, kinds(result.Events), EventKind("apply_started"))
	assert.NotContains(t, kinds(result.Events), EventKind("verification_succeeded"))
}

func TestStageTransitionsUseOnlyPersistedTimestamps(t *testing.T) {
	deployment := sampleDeployment()
	deployment.Attempts[0].Stages = []deploymentmodel.StageExecution{
		{Phase: deploymentmodel.PhaseApply, Status: deploymentmodel.StageSucceeded,
			StartedAt: at(1), FinishedAt: timeRef(4)},
		{Phase: deploymentmodel.PhaseVerification, Status: deploymentmodel.StageSucceeded,
			StartedAt: at(4), FinishedAt: timeRef(8)},
		{Phase: deploymentmodel.PhaseCleanup, Status: deploymentmodel.StageSucceeded,
			StartedAt: at(8), FinishedAt: timeRef(10)},
	}
	builder, _, journal := setupBuilder(t, deployment)
	journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(clusterdomain.JournalEventPage{}, nil)

	result, err := builder.Build(t.Context(), "deployment")
	require.NoError(t, err)
	assert.Equal(t, []EventKind{
		CommitCreated, AttemptStarted,
		StageFinished, StageStarted, StageFinished, StageStarted, StageFinished,
		AttemptSucceeded,
	}, kinds(result.Events))
	assert.Equal(t, deploymentmodel.PhaseApply, result.Events[2].Stage.Phase)
	assert.Equal(t, at(4), result.Events[2].OccurredAt)
	assert.Equal(t, deploymentmodel.PhaseVerification, result.Events[3].Stage.Phase)
	assert.Equal(t, at(4), result.Events[3].OccurredAt)
	assert.Equal(t, deploymentmodel.PhaseCleanup, result.Events[5].Stage.Phase)
	assert.Equal(t, at(8), result.Events[5].OccurredAt)
}

func TestFailureTransitions(t *testing.T) {
	for _, tc := range []struct {
		name           string
		status         deploymentmodel.Status
		object, action string
		exit           *int32
		want           EventKind
	}{
		{name: "task rejected", status: deploymentmodel.Failed, object: "task", action: "rejected", want: TaskRejected},
		{name: "task failed", status: deploymentmodel.Failed, object: "task", action: "failed", want: TaskFailed},
		{name: "container exit", status: deploymentmodel.Failed, object: "container", action: "die", exit: int32Ref(137), want: ContainerExited},
		{name: "interrupted", status: deploymentmodel.Interrupted, object: "task", action: "rejected", want: TaskRejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deployment := sampleDeployment()
			deployment.Status, deployment.Attempts[0].Status = tc.status, tc.status
			deployment.Attempts[0].ErrorCode, deployment.Attempts[0].ErrorDiagnostic = "rollout_failed", "token=private-value registry failed"
			builder, _, journal := setupBuilder(t, deployment)
			event := sourceEvent("e", tc.object, tc.action, 4)
			event.ExitCode = tc.exit
			journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(clusterdomain.JournalEventPage{Events: []clusterdomain.JournalEvent{event}}, nil)
			result, err := builder.Build(t.Context(), "deployment")
			require.NoError(t, err)
			require.Len(t, result.Events, 4)
			assert.Equal(t, tc.want, result.Events[2].Kind)
			assert.Equal(t, Error, result.Events[2].Severity)
			require.NotNil(t, result.Events[2].Diagnostic)
			if tc.exit != nil {
				assert.Equal(t, tc.exit, result.Events[2].Container.ExitCode)
			}
			finish := result.Events[3]
			assert.Equal(t, "rollout_failed", finish.Diagnostic.Code)
			assert.NotContains(t, finish.Diagnostic.Detail, "private-value")
			if tc.status == deploymentmodel.Interrupted {
				assert.Equal(t, AttemptInterrupted, finish.Kind)
			} else {
				assert.Equal(t, AttemptFailed, finish.Kind)
			}
		})
	}
}
func int32Ref(value int32) *int32 { return &value }

func TestStructuredServiceChangeAndSafeAllowlist(t *testing.T) {
	builder, _, journal := setupBuilder(t, sampleDeployment())
	event := sourceEvent("e", "service", "update", 5)
	event.Attributes = map[string]string{"image_old": "api:v1", "image_new": "api:v2", "replicas_old": "1", "replicas_new": "3",
		"update_state_old": "updating", "update_state_new": "completed", "environment": "PRIVATE_ENV", "authorization": "PRIVATE_AUTH"}
	journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(clusterdomain.JournalEventPage{Events: []clusterdomain.JournalEvent{event}}, nil)
	result, err := builder.Build(t.Context(), "deployment")
	require.NoError(t, err)
	assert.Equal(t, &Change{Image: &ValueChange{From: "api:v1", To: "api:v2"}, Replicas: &ValueChange{From: "1", To: "3"},
		State: &ValueChange{From: "updating", To: "completed"}}, result.Events[2].Change)
	encoded, encodeErr := json.Marshal(result)
	require.NoError(t, encodeErr)
	assert.NotContains(t, string(encoded), "PRIVATE_")
}

func TestAttemptsCorrelationAndTargets(t *testing.T) {
	deployment := sampleDeployment()
	deployment.Attempts[0].TargetServices = []string{"api", "preserved"}
	deployment.Attempts[0].SkippedServices = []string{"preserved"}
	deployment.Attempts = append(deployment.Attempts, deploymentmodel.Attempt{ID: "a2", Number: 2, Status: deploymentmodel.Succeeded,
		StartedAt: at(11), FinishedAt: timeRef(18), TargetServices: []string{"api"}})
	deployment.AttemptCount = 2
	builder, _, journal := setupBuilder(t, deployment)
	journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, query clusterdomain.JournalQuery) (clusterdomain.JournalEventPage, error) {
		assert.Equal(t, []string{"prod_api"}, query.ServiceNames)
		preserved := sourceEvent("skip", "task", "running", 5)
		preserved.ServiceName = "prod_preserved"
		other := sourceEvent("other", "task", "running", 5)
		other.StackName = "another"
		before := sourceEvent("before", "task", "running", 0)
		return clusterdomain.JournalEventPage{Events: []clusterdomain.JournalEvent{
			sourceEvent("one", "task", "create", 5), sourceEvent("two", "task", "running", 13),
			preserved, other, before,
		}}, nil
	}).Times(2)
	result, err := builder.Build(t.Context(), "deployment")
	require.NoError(t, err)
	var runtime []TimelineEvent
	for _, event := range result.Events {
		if event.Task != nil {
			runtime = append(runtime, event)
		}
	}
	require.Len(t, runtime, 2)
	assert.Equal(t, "a1", runtime[0].Attempt.ID)
	assert.Equal(t, "a2", runtime[1].Attempt.ID)
	assert.Equal(t, []string{"api", "preserved"}, result.Events[1].Selection.Targets)
	assert.Equal(t, []string{"preserved"}, result.Events[1].Selection.Skipped)
}

func TestRunningAttemptUsesOneCurrentUpperBound(t *testing.T) {
	deployment := sampleDeployment()
	deployment.Attempts[0].FinishedAt, deployment.FinishedAt = nil, nil
	deployment.Attempts[0].Status, deployment.Status = deploymentmodel.Running, deploymentmodel.Running
	builder, _, journal := setupBuilder(t, deployment)
	journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, query clusterdomain.JournalQuery) (clusterdomain.JournalEventPage, error) {
		require.NotNil(t, query.To)
		assert.Equal(t, at(20), *query.To)
		return clusterdomain.JournalEventPage{}, nil
	})
	result, err := builder.Build(t.Context(), "deployment")
	require.NoError(t, err)
	assert.Equal(t, []EventKind{CommitCreated, AttemptStarted}, kinds(result.Events))
}

func TestPartialSourceFailures(t *testing.T) {
	for _, tc := range []struct {
		name         string
		git, journal bool
	}{
		{name: "git unavailable", git: true}, {name: "journal unavailable", journal: true}, {name: "both", git: true, journal: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			builder, git, journal := setupBuilder(t, sampleDeployment())
			if tc.git {
				git.EXPECT().Commit(gomock.Any(), "abc123").Return(GitCommit{}, errors.New("secret source error"))
			}
			var journalErr error
			if tc.journal {
				journalErr = errors.New("credential=private")
			}
			journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(clusterdomain.JournalEventPage{}, journalErr)
			result, err := builder.Build(t.Context(), "deployment")
			require.NoError(t, err)
			assert.Equal(t, !tc.git, result.Completeness.CommitResolved)
			assert.Equal(t, !tc.journal, result.Completeness.JournalAvailable)
			assert.Contains(t, kinds(result.Events), AttemptStarted)
			assert.Contains(t, kinds(result.Events), AttemptSucceeded)
		})
	}
}

func TestMissingTargetsNeverBroadensJournalScope(t *testing.T) {
	for _, targets := range [][]string{nil, {}, {"api"}} {
		deployment := sampleDeployment()
		deployment.Attempts[0].TargetServices = targets
		deployment.Attempts[0].SkippedServices = []string{"api"}
		builder, _, _ := setupBuilder(t, deployment)
		result, err := builder.Build(t.Context(), "deployment")
		require.NoError(t, err)
		assert.True(t, result.Completeness.CorrelationIncomplete)
	}
}

func TestOverlappingAttemptsAreNotMisattributed(t *testing.T) {
	deployment := sampleDeployment()
	retry := deployment.Attempts[0]
	retry.ID, retry.Number = "a2", 2
	deployment.Attempts = append(deployment.Attempts, retry)
	builder, _, journal := setupBuilder(t, deployment)
	journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(clusterdomain.JournalEventPage{
		Events: []clusterdomain.JournalEvent{sourceEvent("ambiguous", "task", "running", 4)},
	}, nil).Times(2)
	result, err := builder.Build(t.Context(), "deployment")
	require.NoError(t, err)
	assert.True(t, result.Completeness.CorrelationIncomplete)
	assert.NotContains(t, kinds(result.Events), TaskStarted)
}

func TestJournalPaginationDeduplicationAndDeterminism(t *testing.T) {
	builder, _, journal := setupBuilder(t, sampleDeployment())
	a, b := sourceEvent("a", "task", "create", 5), sourceEvent("b", "task", "running", 5)
	duplicate := a
	duplicate.ID = "duplicate-source-id"
	first := true
	journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, query clusterdomain.JournalQuery) (clusterdomain.JournalEventPage, error) {
		if query.Cursor == "" {
			events := []clusterdomain.JournalEvent{b, a}
			if !first {
				slices.Reverse(events)
			}
			first = false
			return clusterdomain.JournalEventPage{Events: events, NextCursor: "next"}, nil
		}
		assert.Equal(t, "next", query.Cursor)
		return clusterdomain.JournalEventPage{Events: []clusterdomain.JournalEvent{duplicate}}, nil
	}).Times(4)
	firstResult, err := builder.Build(t.Context(), "deployment")
	require.NoError(t, err)
	secondResult, err := builder.Build(t.Context(), "deployment")
	require.NoError(t, err)
	assert.Equal(t, firstResult, secondResult)
	assert.Len(t, firstResult.Events, 5)
	for _, event := range firstResult.Events {
		if event.Kind == TaskCreated {
			assert.Equal(t, "a", event.JournalEventID)
			assert.NotEqual(t, event.ID, event.JournalEventID)
		}
	}
}

func TestJournalReadBudgetAndCursorAnomaly(t *testing.T) {
	for _, repeat := range []bool{false, true} {
		t.Run(fmt.Sprint(repeat), func(t *testing.T) {
			builder, _, journal := setupBuilder(t, sampleDeployment())
			calls := 0
			journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ clusterdomain.JournalQuery) (clusterdomain.JournalEventPage, error) {
				calls++
				cursor := fmt.Sprint(calls)
				if repeat {
					cursor = "repeat"
				}
				return clusterdomain.JournalEventPage{NextCursor: cursor}, nil
			}).AnyTimes()
			result, err := builder.Build(t.Context(), "deployment")
			require.NoError(t, err)
			assert.True(t, result.Completeness.JournalTruncated)
			assert.True(t, result.Completeness.Truncated)
			if repeat {
				assert.Equal(t, 2, calls)
			} else {
				assert.Equal(t, maxJournalPages, calls)
			}
		})
	}
}

func TestFatalDeploymentReadAndCancellation(t *testing.T) {
	ctrl := gomock.NewController(t)
	deployments := NewMockDeploymentReader(ctrl)
	deployments.EXPECT().Get(gomock.Any(), "absent").Return(deploymentmodel.Deployment{}, errors.New("not found"))
	_, err := NewBuilder(deployments, NewMockGitReader(ctrl), NewMockEventReader(ctrl), time.Now).Build(t.Context(), "absent")
	require.ErrorContains(t, err, "read deployment")
	builder, _, journal := setupBuilder(t, sampleDeployment())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(clusterdomain.JournalEventPage{}, context.Canceled)
	_, err = builder.Build(ctx, "deployment")
	require.ErrorIs(t, err, context.Canceled)
}

func kinds(events []TimelineEvent) []EventKind {
	result := make([]EventKind, len(events))
	for i, event := range events {
		result[i] = event.Kind
	}
	return result
}

func TestDisabledJournalAndMissingCommitTimestamp(t *testing.T) {
	builder, git, _ := setupBuilder(t, sampleDeployment())
	builder.events = nil
	git.EXPECT().Commit(gomock.Any(), "abc123").Return(GitCommit{}, nil)
	result, err := builder.Build(t.Context(), "deployment")
	require.NoError(t, err)
	assert.False(t, result.Completeness.JournalAvailable)
	assert.False(t, result.Completeness.CommitResolved)
	assert.Equal(t, []EventKind{AttemptStarted, AttemptSucceeded}, kinds(result.Events))
}

func TestUnrecognizedErrorsAndNoise(t *testing.T) {
	builder, _, journal := setupBuilder(t, sampleDeployment())
	failure := sourceEvent("error", "container", "oom", 4)
	failure.Severity, failure.SeverityReason = clusterdomain.JournalSeverityCritical, "oom_killed"
	state := sourceEvent("task", "task", "update", 6)
	state.Attributes = map[string]string{"state_old": "pending", "state_new": "rejected"}
	state.TaskID, state.ActorID = "", "runtime-task"
	exit := sourceEvent("exit", "container", "die", 7)
	exit.ExitCode = int32Ref(0)
	noise := sourceEvent("noise", "container", "exec_create", 5)
	journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(clusterdomain.JournalEventPage{
		Events: []clusterdomain.JournalEvent{failure, noise, state, exit},
	}, nil)
	result, err := builder.Build(t.Context(), "deployment")
	require.NoError(t, err)
	assert.Equal(t, []EventKind{CommitCreated, AttemptStarted, RuntimeError, TaskRejected, ContainerExited, AttemptSucceeded}, kinds(result.Events))
	assert.Equal(t, Critical, result.Events[2].Severity)
	assert.Equal(t, "oom_killed", result.Events[2].Diagnostic.Code)
	assert.Equal(t, "runtime-task", result.Events[3].Task.ID)
	assert.Equal(t, &ValueChange{From: "pending", To: "rejected"}, result.Events[3].Change.State)
	assert.Equal(t, Info, result.Events[4].Severity)
}

func TestCommitAfterStartRemainsChronologicalAndTextIsBounded(t *testing.T) {
	builder, git, journal := setupBuilder(t, sampleDeployment())
	git.EXPECT().Commit(gomock.Any(), "abc123").Return(GitCommit{Time: at(4), Author: strings.Repeat("a", 1000), Message: "token=private-value"}, nil)
	journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(clusterdomain.JournalEventPage{}, nil)
	result, err := builder.Build(t.Context(), "deployment")
	require.NoError(t, err)
	assert.Equal(t, []EventKind{AttemptStarted, CommitCreated, AttemptSucceeded}, kinds(result.Events))
	assert.LessOrEqual(t, utf8.RuneCountInString(result.Events[1].Actor.Name), maxTextChars+1)
	assert.NotContains(t, result.Events[1].Commit.Message, "private-value")
}

func TestInitJobFailureAndInterruptionWithoutLogs(t *testing.T) {
	for _, status := range []deploymentmodel.InitJobStatus{deploymentmodel.InitJobFailed, deploymentmodel.InitJobInterrupted} {
		t.Run(string(status), func(t *testing.T) {
			deployment := sampleDeployment()
			deployment.Attempts[0].InitJobs = []deploymentmodel.InitJobExecution{{Ordinal: 1, JobName: "migrate", ServiceName: "api", Status: status,
				StartedAt: at(2), FinishedAt: at(3), Logs: []byte("password=DO_NOT_RETURN")}}
			builder, _, journal := setupBuilder(t, deployment)
			journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(clusterdomain.JournalEventPage{}, nil)
			result, err := builder.Build(t.Context(), "deployment")
			require.NoError(t, err)
			assert.Equal(t, Error, result.Events[3].Severity)
			assert.Equal(t, "init_job_"+string(status), result.Events[3].Diagnostic.Code)
			encoded, err := json.Marshal(result)
			require.NoError(t, err)
			assert.NotContains(t, string(encoded), "DO_NOT_RETURN")
		})
	}
}

func TestReductionPreservesFailuresAndCausalAnchors(t *testing.T) {
	for _, failureCount := range []int{1, maxTimelineEvents + 1} {
		t.Run(fmt.Sprint(failureCount), func(t *testing.T) {
			builder, _, journal := setupBuilder(t, sampleDeployment())
			events := make([]clusterdomain.JournalEvent, 0, maxTimelineEvents+failureCount)
			// Ordinary runtime events fill the budget before a late failure is returned on a later page.
			for i := range maxTimelineEvents {
				events = append(events, sourceEvent(fmt.Sprint(i), "task", "create", 4))
			}
			for i := range failureCount {
				events = append(events, sourceEvent("failed-"+fmt.Sprint(i), "task", "rejected", 8))
			}
			journal.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, query clusterdomain.JournalQuery) (clusterdomain.JournalEventPage, error) {
				offset := 0
				if query.Cursor != "" {
					var err error
					offset, err = strconv.Atoi(query.Cursor)
					require.NoError(t, err)
				}
				end := min(offset+query.Limit, len(events))
				page := clusterdomain.JournalEventPage{Events: events[offset:end]}
				if end < len(events) {
					page.NextCursor = fmt.Sprint(end)
				}
				return page, nil
			}).AnyTimes()
			result, err := builder.Build(t.Context(), "deployment")
			require.NoError(t, err)
			actualFailures := 0
			for _, event := range result.Events {
				if isFailure(event) {
					actualFailures++
				}
			}
			assert.Equal(t, failureCount, actualFailures)
			assert.Equal(t, CommitCreated, result.Events[0].Kind)
			assert.True(t, result.Completeness.Truncated)
			assert.False(t, result.Completeness.JournalTruncated)
			assert.Positive(t, result.Completeness.OmittedEvents)
			if failureCount < maxTimelineEvents {
				assert.Len(t, result.Events, maxTimelineEvents)
				assert.Contains(t, kinds(result.Events), AttemptStarted)
				assert.Contains(t, kinds(result.Events), AttemptSucceeded)
			} else {
				assert.Len(t, result.Events, failureCount+1)
			}
		})
	}
}
