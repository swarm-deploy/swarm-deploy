package alertmanagement

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/configstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/application/lifecycle"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/application/subscriber"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	eventdispatcher "github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

// Module contains Alert Management services exposed to application entrypoints.
type Module struct {
	// Store persists and queries alerts.
	Store domain.Store
	// Subscriber consumes source events for the alert projection.
	Subscriber *subscriber.TransactionalSubscriber
}

// Container supplies dependencies required by Alert Management.
type Container interface {
	// GetStorage returns the shared database.
	GetStorage() storage.Database
	// GetEventModule returns the event dispatcher module.
	GetEventModule() *event.Module
	// GetConfigStore returns the shared runtime configuration store.
	GetConfigStore() *configstore.ConfigStore
}

// InitModule initializes persistent alert state and event subscriptions.
func InitModule(ctx context.Context, cfg *config.Config, container Container) (*Module, error) {
	store := repository.NewSQLStore(container.GetStorage())
	dispatcher := container.GetEventModule().Dispatcher
	alertLifecycle := lifecycle.NewLifecycle(store, dispatcher,
		func(kind domain.AlertKind, resourceID string) []events.AlertRecipient {
			return cfg.Spec.Notifications.AlertRecipientsFor(string(kind), resourceID)
		})
	handler := subscriber.NewSubscriber(store, alertLifecycle, container.GetConfigStore())
	projection := subscriber.NewTransactionalSubscriber(store, handler)
	module := &Module{Store: store, Subscriber: projection}
	if err := eventdispatcher.SubscribeMany(dispatcher, []events.TypeName{
		events.TypeNameConfigurationChanged,
		events.TypeNameDeployFailed, events.TypeNameDeployPreparationFailed,
		events.TypeNameDeployInterrupted, events.TypeNameDeploySuccess,
		events.TypeNameStackDeletionCancelled,
		events.TypeNameStackUnmanaged,
		events.TypeNameStackDeleted,
		events.TypeNameStackDeletionFailed,
		events.TypeNameNodeDisconnected, events.TypeNameNodeConnected,
		events.TypeNameGitPullFailed, events.TypeNameGitPullSucceeded,
		events.TypeNameMessengerUnavailable, events.TypeNameMessengerAvailable,
		events.TypeNameMessengerMisconfigured, events.TypeNameMessengerDeliverySucceeded,
		events.TypeNameServiceMissed, events.TypeNameServiceDrifted, events.TypeNameServiceDriftFixed,
		events.TypeNameServiceRemovedFromDesired,
	}, "alert-management", projection); err != nil {
		return nil, err
	}
	return module, nil
}
