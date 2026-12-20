package stackloop

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	alertlifecycle "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/application/lifecycle"
	alertsubscriber "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/application/subscriber"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	alertrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/controller/stackloop/drift"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm/consts"
	"go.uber.org/mock/gomock"
)

func TestDriftAlertRecovery(t *testing.T) {
	tests := []struct {
		name           string
		mode           string
		actualReplicas uint64
		retryDeferred  bool
		protected      bool
		wantFixed      bool
		wantStatus     alertdomain.AlertStatus
	}{
		{
			name: "completed replicated job clears prior replica drift",
			mode: consts.ServiceModeReplicatedJob, wantFixed: true, wantStatus: alertdomain.AlertStatusResolved,
		},
		{
			name:           "regular reconciliation confirms manual recovery",
			actualReplicas: 3, wantFixed: true, wantStatus: alertdomain.AlertStatusResolved,
		},
		{
			name:           "deferred retry must not hide confirmed manual recovery",
			actualReplicas: 3, retryDeferred: true, protected: true,
			wantFixed: true, wantStatus: alertdomain.AlertStatusResolved,
		},
		{
			name:           "deferred retry retains alert while replica drift remains",
			actualReplicas: 2, retryDeferred: true, protected: true,
			wantStatus: alertdomain.AlertStatusOpen,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			db, _ := newSQLState(t)
			alerts := alertrepository.NewSQLStore(db)
			subscriber := alertsubscriber.NewTransactionalSubscriber(alerts, alertsubscriber.NewSubscriber(alerts,
				alertlifecycle.NewLifecycle(alerts, &dispatcher.NopDispatcher{}, func(alertdomain.AlertKind, string) []events.AlertRecipient { return nil }), &config.Config{}))
			desiredReplicas := uint64(3)
			reason := "replica count differs: desired=3 actual=1"
			live := swarm.StackService{Name: "api", Replicas: &tt.actualReplicas}
			if tt.mode == consts.ServiceModeReplicatedJob {
				desiredReplicas = 1
				reason = "replica count differs: desired=1 actual=0"
				live = swarm.StackService{Name: "api", Mode: tt.mode, CompletedTasks: 1}
			}
			at := time.Now().UTC()
			require.NoError(t, subscriber.Handle(ctx, events.Envelope{
				ID: "drift-detected", OccurredAt: at,
				Event: &events.ServiceDrifted{
					StackName: "app", ServiceName: "api",
					Reason: reason,
				},
			}))

			if live.Replicas != nil {
				// The manual API operation reports a mutation, not verified convergence.
				require.NoError(t, subscriber.Handle(ctx, events.Envelope{
					ID: "replicas-changed", OccurredAt: at.Add(time.Second),
					Event: &events.ServiceReplicasIncreased{
						StackName: "app", ServiceName: "api",
						PreviousReplicas: 1, CurrentReplicas: tt.actualReplicas,
					},
				}))
			}

			desired := &compose.File{Compose: compose.Compose{Services: compose.Services{{
				Name: "api", Deploy: compose.ServiceDeploy{Mode: tt.mode, Replicas: &desiredReplicas},
			}}}}
			verified, err := drift.NewAnalyzer().Analyze(drift.AnalyzeRequest{
				Stack:   config.StackSpec{Name: "app"},
				Desired: *desired,
				Live:    []swarm.StackService{live},
			})
			require.NoError(t, err)

			publisher := dispatcher.NewMockDispatcher(gomock.NewController(t))
			fixedEvents := 0
			publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(
				func(ctx context.Context, event events.Event) error {
					if _, ok := event.(*events.ServiceDriftFixed); ok {
						fixedEvents++
					}
					return subscriber.Handle(ctx, events.Envelope{
						ID: "verified-reconciliation", OccurredAt: at.Add(2 * time.Second), Event: event,
					})
				},
			).AnyTimes()

			payload := &pipelinePayload{
				Desired: desired, RetryDeferred: tt.retryDeferred,
				Drift: verified.Drifts, RemainingDrift: verified.Drifts,
			}
			if tt.protected {
				payload.ProtectedServices = []string{"api"}
			}
			reconciler := &Reconciler{event: publisher}
			previous := model.Stack{DriftedServices: map[string]bool{"api": true}, Services: map[string]model.Service{
				"api": {SyncStatus: model.SyncStatusOutOfSync},
			}}
			require.NoError(t, reconciler.publishDriftEvents(ctx, ReconciliationRequest{
				Stack: config.StackSpec{Name: "app"}, Commit: "current",
			}, previous, payload))

			if tt.wantFixed {
				assert.Equal(t, 1, fixedEvents, "confirmed convergence must publish ServiceDriftFixed")
			} else {
				assert.Zero(t, fixedEvents, "unresolved drift must not publish ServiceDriftFixed")
			}
			stored, err := alerts.List(ctx, alertdomain.ListFilter{Kind: alertdomain.AlertKindServiceDrift})
			require.NoError(t, err)
			require.Len(t, stored, 1)
			assert.Equal(t, tt.wantStatus, stored[0].Status)
		})
	}
}
