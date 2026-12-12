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

			builder := NewBuilder(alerts, deployments, timelines)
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

		dossier, err := NewBuilder(alerts, deployments, nil).Build(t.Context(), Request{Stack: "prod"})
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

		alerts.EXPECT().Get(gomock.Any(), "alert-404").Return(alertdomain.Alert{}, alertdomain.ErrAlertNotFound)
		deployments.EXPECT().Get(gomock.Any(), "dep-404").Return(deploymentmodel.Deployment{}, deploymentmodel.ErrNotFound)

		dossier, err := NewBuilder(alerts, deployments, nil).Build(t.Context(), Request{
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

		dossier, err := NewBuilder(alerts, deployments, nil).Build(t.Context(), Request{Stack: "prod"})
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

		dossier, err := NewBuilder(alerts, deployments, nil).Build(t.Context(), Request{Stack: "prod"})
		require.NoError(t, err)
		assert.Equal(t, SourceStatusOK, dossier.Completeness.AlertsStatus)
		assert.Equal(t, SourceStatusError, dossier.Completeness.DeploymentsStatus)
		assert.Equal(t, 1, dossier.Completeness.SourceErrors)
	})

	t.Run("explicit get store error goes to failed ids while sibling succeeds", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		alerts := NewMockAlertReader(ctrl)
		deployments := NewMockDeploymentReader(ctrl)

		alerts.EXPECT().Get(gomock.Any(), "alert-err").Return(alertdomain.Alert{}, dbErr)
		deployments.EXPECT().Get(gomock.Any(), "dep-404").Return(deploymentmodel.Deployment{}, deploymentmodel.ErrNotFound)

		dossier, err := NewBuilder(alerts, deployments, nil).Build(t.Context(), Request{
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

		_, err := NewBuilder(alerts, deployments, nil).Build(t.Context(), Request{Stack: "prod"})
		require.Error(t, err)
		assert.ErrorIs(t, err, dbErr)
	})
}
