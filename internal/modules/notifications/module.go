package notifications

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/notifications/actions"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/notifications/alerts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/notifications/eventnotify"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/notifications/notifiers"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

// ReleaseEnrichment configures optional snapshot-based deployment notification enrichment.
type ReleaseEnrichment struct {
	// Enabled activates release metadata lookup for DeploySuccess notifications.
	Enabled bool
	// Deployments loads persisted desired snapshots without reading Release Management tables.
	Deployments eventnotify.DesiredReader
}

// InitModule registers notification subscribers before the Event worker starts.
func InitModule(
	ctx context.Context, spec config.NotificationSpec, origin, basePath string, language config.Language,
	bus dispatcher.Dispatcher, outboxRepository *outbox.Repository, db storage.Database,
	releaseOptions ...ReleaseEnrichment,
) error {
	slog.InfoContext(ctx, "[notifications] init notification subscribers")
	var actionBuilder actions.Builder = actions.NoopBuilder{}
	if origin != "" {
		router := weblinks.NewRouter(origin, basePath)
		builder, err := actions.NewBuilder(router, string(language.Effective()))
		if err != nil {
			return fmt.Errorf("init notification actions: %w", err)
		}
		actionBuilder = builder
	}
	var release ReleaseEnrichment
	if len(releaseOptions) > 0 {
		release = releaseOptions[0]
	}
	if err := registerEventSubscribers(ctx, bus, spec, actionBuilder, release); err != nil {
		return fmt.Errorf("init notification subscribers: %w", err)
	}
	if err := alerts.Register(ctx, bus, outboxRepository, db, spec, actionBuilder); err != nil {
		return fmt.Errorf("init alert notifications: %w", err)
	}
	return nil
}

func registerEventSubscribers(
	ctx context.Context, bus dispatcher.Dispatcher, spec config.NotificationSpec, actionBuilder actions.Builder,
	release ReleaseEnrichment,
) error {
	subscribersCount := 0
	for eventType, routes := range spec.Events {
		if eventType == events.TypeNameSendNotificationFailed {
			slog.WarnContext(ctx, "ignoring retired notification route", "event_type", eventType,
				"config_key", "notifications.events.SendNotificationFailed")
			continue
		}
		if !eventType.Valid() {
			return fmt.Errorf("unknown notifications.events event type %q", eventType)
		}

		defaultTemplate, ok := eventnotify.StandardTemplate(eventType)
		if !ok {
			return fmt.Errorf("notification template is not defined for event type %q", eventType)
		}
		count, err := registerTelegramNotifications(
			bus, eventType, spec.Messengers.Telegram, routes.Telegram, defaultTemplate, actionBuilder, release,
		)
		if err != nil {
			return err
		}
		subscribersCount += count
		if err = registerCustomNotifications(bus, eventType, routes.Custom, actionBuilder, release); err != nil {
			return err
		}
		subscribersCount += len(routes.Custom)
	}

	if len(spec.Events) == 0 {
		slog.InfoContext(ctx, "[notifications] notification subscribers not found")
	} else {
		slog.InfoContext(ctx, "[notifications] notification subscribers registered",
			slog.Int("subscribers", subscribersCount))
	}

	return nil
}

func registerTelegramNotifications(
	bus dispatcher.Dispatcher,
	eventType events.TypeName,
	telegram config.NotificationTelegramSpec,
	channels []config.TelegramChannel,
	defaultTemplate string,
	actionBuilder actions.Builder,
	release ReleaseEnrichment,
) (int, error) {
	count := 0
	botID, _, _ := strings.Cut(string(telegram.BotToken.Content), ":")
	botIdentity := sha256.Sum256([]byte(botID))
	for ruleIndex, channel := range channels {
		for _, chatName := range channel.ChatNames() {
			chat := telegram.Chats[chatName]
			notifier, err := notifiers.NewTelegramNotifier(
				chatName, string(telegram.BotToken.Content), chat.ID, bus,
				notifiers.TelegramOptions{
					ChatThreadID: chat.ThreadID, Message: channel.Message, DefaultMessage: defaultTemplate,
					Retries: telegram.Retries, SOCKS5Address: telegram.Proxy.SOCKS5.Address.Value,
				},
			)
			if err != nil {
				return 0, fmt.Errorf("build telegram notifier %q: %w", chatName, err)
			}
			// Each rule has its own delivery, keyed by its physical destination across alias changes.
			id := fmt.Sprintf("notification:telegram:%x:%s:%d:%d", botIdentity, chat.ID, chat.ThreadID, ruleIndex)
			if err = bus.Subscribe(
				eventType, id, dispatcher.External(newEventSubscriber(notifier, actionBuilder, release)),
			); err != nil {
				return 0, err
			}
			count++
		}
	}
	return count, nil
}

func registerCustomNotifications(
	bus dispatcher.Dispatcher, eventType events.TypeName, channels []config.CustomChannel,
	actionBuilder actions.Builder, release ReleaseEnrichment,
) error {
	for _, channel := range channels {
		notifier := notifiers.NewCustomWebhookNotifier(
			channel.Name, channel.URL.Value.String(), channel.Method, channel.Header,
		)
		identity := sha256.Sum256([]byte(channel.Method + " " + channel.URL.Value.String()))
		id := fmt.Sprintf("notification:custom:%s:%x", channel.Name, identity)
		if err := bus.Subscribe(
			eventType, id, dispatcher.External(newEventSubscriber(notifier, actionBuilder, release)),
		); err != nil {
			return err
		}
	}
	return nil
}

func newEventSubscriber(
	notifier notifiers.Notifier,
	actionBuilder actions.Builder,
	release ReleaseEnrichment,
) *eventnotify.Subscriber {
	if release.Enabled {
		return eventnotify.NewSubscriber(notifier, actionBuilder, release.Deployments)
	}
	return eventnotify.NewSubscriber(notifier, actionBuilder)
}
