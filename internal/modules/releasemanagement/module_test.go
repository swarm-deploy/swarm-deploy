package releasemanagement

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	releasemodel "github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"go.uber.org/mock/gomock"
)

func TestModuleDisabledDoesNotRegisterProjection(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[enabled], func(t *testing.T) {
			db := testutil.OpenSQLite(t)
			bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
			eventModule := &event.Module{Dispatcher: bus, Bus: bus}
			deploymentModule := &deployments.Module{Store: deploymentstore.NewStore(db)}
			container := NewMockContainer(gomock.NewController(t))
			container.EXPECT().GetStorage().Return(db)
			if enabled {
				container.EXPECT().GetEventModule().Return(eventModule)
				container.EXPECT().GetDeploymentsModule().Return(deploymentModule)
			}
			module, err := InitModule(t.Context(), &config.Config{Spec: config.Spec{
				ReleaseManagement: config.ReleaseManagementSpec{Enabled: enabled},
			}}, container)
			require.NoError(t, err)
			assert.Equal(t, enabled, module.Enabled)

			for _, lifecycleEvent := range []events.Event{
				&events.DeploySuccess{DeployEvent: events.DeployEvent{Services: []compose.Service{{Name: "api"}}}},
				&events.DeployFailed{DeployEvent: events.DeployEvent{Services: []compose.Service{{Name: "api"}}}},
				&events.DeployInterrupted{Services: []compose.Service{{Name: "api"}}},
			} {
				require.NoError(t, bus.Publish(t.Context(), lifecycleEvent))
				handled, processErr := bus.ProcessNext(t.Context())
				require.NoError(t, processErr)
				assert.Equal(t, enabled, handled)
			}
			page, err := module.Store.List(t.Context(), releasemodel.ListFilter{Limit: 10})
			require.NoError(t, err)
			assert.Empty(t, page.Releases)
		})
	}
}
