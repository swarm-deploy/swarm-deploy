package incidentdossier

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	"go.uber.org/mock/gomock"
)

func TestBuildTimelineReductionUpdatesCompletenessAndContainerCounts(t *testing.T) {
	baseTime := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	makeEvents := func(total int) []deploymenttimeline.TimelineEvent {
		events := make([]deploymenttimeline.TimelineEvent, 0, total)
		for i := range total {
			kind := deploymenttimeline.ContainerExited
			if i == 0 {
				kind = deploymenttimeline.CommitCreated
			} else if i%2 == 1 {
				kind = deploymenttimeline.ContainerStarted
			}
			events = append(events, deploymenttimeline.TimelineEvent{
				ID:         fmt.Sprintf("ev-%03d", i),
				OccurredAt: baseTime.Add(time.Duration(i) * time.Second),
				Kind:       kind,
				Severity:   deploymenttimeline.Info,
				Title:      fmt.Sprintf("event %d", i),
			})
		}
		return events
	}

	cases := []struct {
		name               string
		totalEvents        int
		initialOmitted     int
		initialTruncated   bool
		journalTruncated   bool
		wantEvents         int
		wantOmitted        int
		wantTruncated      bool
		wantContainerFound int
	}{
		{
			name:               "24 events fit without reduction",
			totalEvents:        24,
			initialOmitted:     0,
			initialTruncated:   false,
			wantEvents:         24,
			wantOmitted:        0,
			wantTruncated:      false,
			wantContainerFound: 23,
		},
		{
			name:               "25 events reduce to 24 and mark truncated",
			totalEvents:        25,
			initialOmitted:     0,
			initialTruncated:   false,
			wantEvents:         24,
			wantOmitted:        1,
			wantTruncated:      true,
			wantContainerFound: 24,
		},
		{
			name:               "60 events with 7 already omitted yield 43 omitted and preserve prior flags",
			totalEvents:        60,
			initialOmitted:     7,
			initialTruncated:   false,
			journalTruncated:   true,
			wantEvents:         24,
			wantOmitted:        43,
			wantTruncated:      true,
			wantContainerFound: 59,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			alerts := NewMockAlertReader(ctrl)
			deployments := NewMockDeploymentReader(ctrl)
			timelines := NewMockTimelineBuilder(ctrl)

			dep := deploymentmodel.Deployment{
				ID:        "dep-1",
				Stack:     "prod",
				Status:    deploymentmodel.Failed,
				StartedAt: baseTime,
			}
			deployments.EXPECT().Get(gomock.Any(), "dep-1").Return(dep, nil)
			alerts.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil)
			timelines.EXPECT().Build(gomock.Any(), "dep-1").Return(deploymenttimeline.DeploymentTimeline{
				Completeness: deploymenttimeline.Completeness{
					CommitResolved:        true,
					JournalAvailable:      true,
					JournalTruncated:      tc.journalTruncated,
					CorrelationIncomplete: true,
					OmittedEvents:         tc.initialOmitted,
					Truncated:             tc.initialTruncated,
				},
				Events: makeEvents(tc.totalEvents),
			}, nil)

			builder := NewBuilder(alerts, deployments, timelines, nil)
			dossier, err := builder.Build(t.Context(), Request{
				DeploymentIDs:   []string{"dep-1"},
				IncludeTimeline: true,
			})
			require.NoError(t, err)
			require.Len(t, dossier.Timelines, 1)

			tl := dossier.Timelines[0]
			assert.Len(t, tl.Events, tc.wantEvents)
			assert.Equal(t, tc.totalEvents, tl.TotalEvents)
			assert.Equal(t, tc.wantOmitted, tl.Completeness.OmittedEvents)
			assert.Equal(t, tc.wantTruncated, tl.Completeness.Truncated)
			assert.Equal(t, tc.journalTruncated, tl.Completeness.JournalTruncated)
			assert.True(t, tl.Completeness.CorrelationIncomplete)
			assert.True(t, tl.Completeness.CommitResolved)
			assert.True(t, tl.Completeness.JournalAvailable)
			assert.Equal(t, tc.wantContainerFound, tl.ContainerEventsFound)
			assert.Equal(t, countContainerTimelineEvents(tl.Events), tl.ContainerEventsShown)
			if tc.totalEvents > maxTimelineEvents {
				assert.Greater(t, tl.ContainerEventsFound, tl.ContainerEventsShown)
			}
		})
	}
}

func TestBuildDistinguishesEmptyNotFoundPartialAndTotalStoreFailures(t *testing.T) {
	dbErr := errors.New("sqlite busy")

	t.Run("empty database reports ok sources and zero errors", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		alerts := NewMockAlertReader(ctrl)
		deployments := NewMockDeploymentReader(ctrl)

		alerts.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil)
		deployments.EXPECT().List(gomock.Any(), gomock.Any()).Return(deploymentmodel.Page{}, nil)

		dossier, err := NewBuilder(alerts, deployments, nil, nil).Build(t.Context(), Request{Stack: "prod"})
		require.NoError(t, err)
		assert.Equal(t, SourceStatusOK, dossier.Completeness.AlertsStatus)
		assert.Equal(t, SourceStatusOK, dossier.Completeness.DeploymentsStatus)
		assert.Zero(t, dossier.Completeness.SourceErrors)
		assert.Empty(t, dossier.Completeness.MissingAlertIDs)
		assert.Empty(t, dossier.Completeness.FailedAlertIDs)
	})

	t.Run("missing explicit ids are reported as missing not failed", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		alerts := NewMockAlertReader(ctrl)
		deployments := NewMockDeploymentReader(ctrl)

		alerts.EXPECT().Find(gomock.Any(), alertdomain.FindFilter{ID: "alert-404"}).Return(nil, nil)
		deployments.EXPECT().Get(gomock.Any(), "dep-404").Return(deploymentmodel.Deployment{}, deploymentmodel.ErrNotFound)

		dossier, err := NewBuilder(alerts, deployments, nil, nil).Build(t.Context(), Request{
			AlertIDs:      []string{"alert-404"},
			DeploymentIDs: []string{"dep-404"},
		})
		require.NoError(t, err)
		assert.Equal(t, SourceStatusOK, dossier.Completeness.AlertsStatus)
		assert.Equal(t, SourceStatusOK, dossier.Completeness.DeploymentsStatus)
		assert.Equal(t, []string{"alert-404"}, dossier.Completeness.MissingAlertIDs)
		assert.Equal(t, []string{"dep-404"}, dossier.Completeness.MissingDeploymentIDs)
		assert.Empty(t, dossier.Completeness.FailedAlertIDs)
		assert.Empty(t, dossier.Completeness.FailedDeploymentIDs)
		assert.Zero(t, dossier.Completeness.SourceErrors)
	})

	t.Run("only alerts store fails returns partial dossier with alerts error", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		alerts := NewMockAlertReader(ctrl)
		deployments := NewMockDeploymentReader(ctrl)

		alerts.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, dbErr)
		deployments.EXPECT().List(gomock.Any(), gomock.Any()).Return(deploymentmodel.Page{}, nil)

		dossier, err := NewBuilder(alerts, deployments, nil, nil).Build(t.Context(), Request{Stack: "prod"})
		require.NoError(t, err)
		assert.Equal(t, SourceStatusError, dossier.Completeness.AlertsStatus)
		assert.Equal(t, SourceStatusOK, dossier.Completeness.DeploymentsStatus)
		assert.Equal(t, 1, dossier.Completeness.SourceErrors)
	})

	t.Run("only deployments store fails returns partial dossier with deployments error", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		alerts := NewMockAlertReader(ctrl)
		deployments := NewMockDeploymentReader(ctrl)

		alerts.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil)
		deployments.EXPECT().List(gomock.Any(), gomock.Any()).Return(deploymentmodel.Page{}, dbErr)

		dossier, err := NewBuilder(alerts, deployments, nil, nil).Build(t.Context(), Request{Stack: "prod"})
		require.NoError(t, err)
		assert.Equal(t, SourceStatusOK, dossier.Completeness.AlertsStatus)
		assert.Equal(t, SourceStatusError, dossier.Completeness.DeploymentsStatus)
		assert.Equal(t, 1, dossier.Completeness.SourceErrors)
	})

	t.Run("explicit get store error goes to failed ids while sibling succeeds", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		alerts := NewMockAlertReader(ctrl)
		deployments := NewMockDeploymentReader(ctrl)

		alerts.EXPECT().Find(gomock.Any(), alertdomain.FindFilter{ID: "alert-err"}).Return(nil, dbErr)
		deployments.EXPECT().Get(gomock.Any(), "dep-404").Return(deploymentmodel.Deployment{}, deploymentmodel.ErrNotFound)

		dossier, err := NewBuilder(alerts, deployments, nil, nil).Build(t.Context(), Request{
			AlertIDs:      []string{"alert-err"},
			DeploymentIDs: []string{"dep-404"},
		})
		require.NoError(t, err)
		assert.Equal(t, SourceStatusError, dossier.Completeness.AlertsStatus)
		assert.Equal(t, SourceStatusOK, dossier.Completeness.DeploymentsStatus)
		assert.Equal(t, []string{"alert-err"}, dossier.Completeness.FailedAlertIDs)
		assert.Empty(t, dossier.Completeness.MissingAlertIDs)
		assert.Equal(t, []string{"dep-404"}, dossier.Completeness.MissingDeploymentIDs)
		assert.Equal(t, 1, dossier.Completeness.SourceErrors)
	})

	t.Run("both stores failing returns error instead of empty dossier", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		alerts := NewMockAlertReader(ctrl)
		deployments := NewMockDeploymentReader(ctrl)

		alerts.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, dbErr)
		deployments.EXPECT().List(gomock.Any(), gomock.Any()).Return(deploymentmodel.Page{}, dbErr)

		_, err := NewBuilder(alerts, deployments, nil, nil).Build(t.Context(), Request{Stack: "prod"})
		require.Error(t, err)
		assert.ErrorIs(t, err, dbErr)
	})
}

func TestBuildNodeJournalSampling(t *testing.T) {
	opened := time.Date(2026, 12, 10, 6, 51, 59, 0, time.UTC)
	recovered := opened.Add(2 * time.Second)
	many := make([]clusterdomain.JournalEvent, 0, maxNodeJournalEvents+2)
	many = append(many, clusterdomain.JournalEvent{
		ID: "noise-health", NodeID: "node-1", OccurredAt: opened, ObjectType: "container", Action: "health_status",
	})
	for i := range maxNodeJournalEvents + 1 {
		many = append(many, clusterdomain.JournalEvent{
			ID: fmt.Sprintf("die-%d", i), NodeID: "node-1", OccurredAt: opened.Add(time.Duration(i) * time.Second),
			ObjectType: "container", Action: "die", StackName: "prod", ServiceName: "prod_api",
			ExitCode: new(int32(137)), Attributes: map[string]string{"secret": "do-not-copy"},
		})
	}

	cases := []struct {
		name             string
		includeTimeline  bool
		allowNodeJournal bool
		nilJournal       bool
		resolvedAt       *time.Time
		page             clusterdomain.JournalEventPage
		searchErr        error
		wantSamples      int
		wantStatus       SourceStatus
		wantTruncated    bool
		wantEvents       int
		wantEnd          time.Time
	}{
		{
			name:             "omitted when include timeline is false",
			includeTimeline:  false,
			allowNodeJournal: true,
			wantSamples:      0,
		},
		{
			name:             "unchecked when caller policy denies node journal",
			includeTimeline:  true,
			allowNodeJournal: false,
			wantSamples:      1,
			wantStatus:       SourceStatusUnchecked,
			wantEnd:          opened.Add(nodeRecoveryWindow),
		},
		{
			name:             "unchecked when journal reader is not configured",
			includeTimeline:  true,
			allowNodeJournal: true,
			nilJournal:       true,
			wantSamples:      1,
			wantStatus:       SourceStatusUnchecked,
			wantEnd:          opened.Add(nodeRecoveryWindow),
		},
		{
			name:             "error status on journal failure",
			includeTimeline:  true,
			allowNodeJournal: true,
			searchErr:        clusterdomain.ErrJournalUnavailable,
			wantSamples:      1,
			wantStatus:       SourceStatusError,
			wantEnd:          opened.Add(nodeRecoveryWindow),
		},
		{
			name:             "resolved alert extends window past recovery and preserves stack_name",
			includeTimeline:  true,
			allowNodeJournal: true,
			resolvedAt:       &recovered,
			page: clusterdomain.JournalEventPage{Events: []clusterdomain.JournalEvent{
				{ID: "node-down", NodeID: "node-1", OccurredAt: opened, ObjectType: "node", Action: "disconnected"},
				{ID: "noise", NodeID: "node-1", OccurredAt: opened, ObjectType: "container", Action: "exec_start"},
				{ID: "exit-1", NodeID: "node-1", OccurredAt: recovered.Add(time.Second), ObjectType: "container",
					Action: "die", StackName: "prod", ServiceName: "prod_api", TaskID: "t1", ExitCode: new(int32(137))},
			}},
			wantSamples: 1,
			wantStatus:  SourceStatusOK,
			wantEvents:  2,
			wantEnd:     recovered.Add(nodeRecoveryWindow),
		},
		{
			name:             "page cursor marks truncated",
			includeTimeline:  true,
			allowNodeJournal: true,
			page:             clusterdomain.JournalEventPage{NextCursor: "next"},
			wantSamples:      1,
			wantStatus:       SourceStatusOK,
			wantTruncated:    true,
			wantEnd:          opened.Add(nodeRecoveryWindow),
		},
		{
			name:             "sample cap marks truncated and filters non-lifecycle events",
			includeTimeline:  true,
			allowNodeJournal: true,
			page:             clusterdomain.JournalEventPage{Events: many},
			wantSamples:      1,
			wantStatus:       SourceStatusOK,
			wantTruncated:    true,
			wantEvents:       maxNodeJournalEvents,
			wantEnd:          opened.Add(nodeRecoveryWindow),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			alerts := NewMockAlertReader(ctrl)
			deployments := NewMockDeploymentReader(ctrl)
			var journal NodeEventReader
			var mockJournal *MockNodeEventReader
			if !tc.nilJournal {
				mockJournal = NewMockNodeEventReader(ctrl)
				journal = mockJournal
			}

			alert := alertdomain.Alert{
				ID:           "alert-node-1",
				Fingerprint:  alertdomain.NodeDisconnectedFingerprint("node-1"),
				Kind:         alertdomain.AlertKindNodeDisconnected,
				Status:       alertdomain.AlertStatusOpen,
				ResourceType: alertdomain.ResourceTypeNode,
				ResourceID:   "node-1",
				Title:        "Node disconnected",
				Occurrences:  1,
				OpenedAt:     opened,
				UpdatedAt:    opened,
				ResolvedAt:   tc.resolvedAt,
			}
			alerts.EXPECT().Find(gomock.Any(), alertdomain.FindFilter{ID: "alert-node-1"}).Return(&alert, nil)
			if tc.includeTimeline && tc.allowNodeJournal && !tc.nilJournal {
				expectedTo := tc.wantEnd
				mockJournal.EXPECT().SearchEvents(gomock.Any(), clusterdomain.JournalQuery{
					From:        opened.Add(-nodePreWindow),
					To:          &expectedTo,
					NodeIDs:     []string{"node-1"},
					ObjectTypes: []string{nodeObjectTypeNode, nodeObjectTypeContainer, nodeObjectTypeDaemon},
					Ascending:   true,
					Limit:       nodeJournalScanLimit,
				}).Return(tc.page, tc.searchErr)
			}

			dossier, err := NewBuilder(alerts, deployments, nil, journal).Build(t.Context(), Request{
				AlertIDs:         []string{"alert-node-1"},
				IncludeTimeline:  tc.includeTimeline,
				AllowNodeJournal: tc.allowNodeJournal,
			})
			require.NoError(t, err)
			require.Len(t, dossier.NodeJournal, tc.wantSamples)
			if tc.wantSamples == 0 {
				return
			}
			sample := dossier.NodeJournal[0]
			assert.Equal(t, "alert-node-1", sample.AlertID)
			assert.Equal(t, "node-1", sample.NodeID)
			assert.Equal(t, opened.Add(-nodePreWindow), sample.From)
			assert.Equal(t, tc.wantEnd, sample.To)
			assert.Equal(t, tc.wantStatus, sample.Status)
			assert.Equal(t, tc.wantTruncated, sample.Truncated)
			assert.Len(t, sample.Events, tc.wantEvents)
			if tc.name == "resolved alert extends window past recovery and preserves stack_name" {
				assert.Equal(t, "prod", sample.Events[1].StackName)
				assert.Equal(t, "prod_api", sample.Events[1].ServiceName)
			}
		})
	}
}
