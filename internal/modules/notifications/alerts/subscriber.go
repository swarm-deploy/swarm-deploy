package alerts

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/notifications/actions"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/notifications/notifiers"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

const (
	telegramMessageLimit     = 4096
	telegramHTMLParseMode    = "HTML"
	syncFailedErrorTruncated = "\n\n[error truncated]"
)

// SubscriptionID identifies one physical destination across configuration alias changes.
func SubscriptionID(recipient events.AlertRecipient) string {
	return "alert:telegram:" + recipient.BotIdentity + ":" +
		base64.RawURLEncoding.EncodeToString([]byte(recipient.ChatID)) + ":" + strconv.FormatInt(recipient.ThreadID, 10)
}

func parseSubscriptionID(id string) (events.AlertRecipient, error) {
	parts := strings.Split(id, ":")
	if len(parts) != 5 || parts[0] != "alert" || parts[1] != "telegram" {
		return events.AlertRecipient{}, fmt.Errorf("invalid alert subscription ID")
	}
	chat, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return events.AlertRecipient{}, err
	}
	thread, err := strconv.ParseInt(parts[4], 10, 64)
	if err != nil {
		return events.AlertRecipient{}, err
	}
	return events.AlertRecipient{BotIdentity: parts[2], ChatID: string(chat), ThreadID: thread}, nil
}

// Register subscribes all configured and persisted physical destinations to both transitions.
func Register(
	ctx context.Context, bus dispatcher.Dispatcher, outboxRepository *outbox.Repository,
	db storage.Database, spec config.NotificationSpec, actionBuilder actions.Builder,
) error {
	store := NewStore(db)
	if err := pruneCompleted(ctx, db, store, outboxRepository); err != nil {
		return err
	}
	recipients := make(map[events.AlertRecipient]bool)
	for _, recipient := range spec.AlertRecipients("default") {
		recipients[recipient] = true
	}
	for kind := range spec.Alerts {
		if kind == "default" {
			continue
		}
		for _, recipient := range spec.AlertRecipients(kind) {
			recipients[recipient] = true
		}
	}
	known, err := store.KnownRecipients(ctx)
	if err != nil {
		return err
	}
	for _, recipient := range known {
		recipients[recipient] = true
	}
	pending, err := outboxRepository.ListDeliveries(ctx, outbox.ListDeliveriesFilter{
		SubscriptionIDPrefix: "alert:telegram:",
		Statuses: []outbox.DeliveryStatus{
			outbox.DeliveryStatusPending,
			outbox.DeliveryStatusProcessing,
			outbox.DeliveryStatusFailed,
		},
	})
	if err != nil {
		return err
	}
	for _, delivery := range pending {
		recipient, parseErr := parseSubscriptionID(delivery.SubscriptionID)
		if parseErr != nil {
			return fmt.Errorf("recover alert notification subscription: %w", parseErr)
		}
		recipients[recipient] = true
	}
	for recipient := range recipients {
		handler := dispatcher.External(&Subscriber{
			store: store, outbox: outboxRepository, db: db,
			spec: spec, recipient: recipient, publisher: bus, now: time.Now,
			actionBuilder: actionBuilder, newNotifier: notifiers.NewTelegramNotifier,
		})
		id := SubscriptionID(recipient)
		if err = bus.Subscribe(events.TypeNameAlertOpened, id, handler); err != nil {
			return err
		}
		if err = bus.Subscribe(events.TypeNameAlertResolved, id, handler); err != nil {
			return err
		}
	}
	return nil
}

func pruneCompleted(
	ctx context.Context, db storage.Database, store *Store, outboxRepository *outbox.Repository,
) error {
	return db.WithinTransaction(ctx, func(ctx context.Context) error {
		alertIDs, err := store.CompletedAlertIDs(ctx)
		if err != nil {
			return err
		}
		// Bound the SQL parameters for both the retention lookup and the delete.
		const batchSize = 500
		for batch := range slices.Chunk(alertIDs, batchSize) {
			retained, inspectErr := outboxRepository.RetainedAlertLifecycleIDs(ctx, batch)
			if inspectErr != nil {
				return inspectErr
			}
			deletable := slices.DeleteFunc(batch, func(id string) bool { return retained[id] })
			if err = store.DeleteCompleted(ctx, deletable); err != nil {
				return err
			}
		}
		return nil
	})
}

type telegramFactory func(name, token, chatID string, publisher interface {
	Publish(context.Context, events.Event) error
}, options notifiers.TelegramOptions) (notifiers.Notifier, error)

// Subscriber delivers both lifecycle phases for one physical Telegram recipient.
type Subscriber struct {
	store         *Store
	outbox        *outbox.Repository
	db            storage.Database
	spec          config.NotificationSpec
	recipient     events.AlertRecipient
	publisher     dispatcher.Dispatcher
	now           func() time.Time
	newNotifier   telegramFactory
	actionBuilder actions.Builder
}

// Handle applies an alert transition, with durable per-recipient progress.
func (s *Subscriber) Handle(ctx context.Context, envelope events.Envelope) error {
	if err := pruneCompleted(ctx, s.db, s.store, s.outbox); err != nil {
		return err
	}
	switch event := envelope.Event.(type) {
	case *events.AlertOpened:
		for _, recipient := range event.Recipients {
			if recipient == s.recipient {
				return s.opened(ctx, event.Alert)
			}
		}
		return nil
	case *events.AlertResolved:
		return s.resolved(ctx, event)
	default:
		return nil
	}
}

func (s *Subscriber) opened(ctx context.Context, alert events.AlertSnapshot) error {
	if err := s.store.Ensure(ctx, alert.ID, s.recipient); err != nil {
		return err
	}
	link, err := s.store.Get(ctx, alert.ID, s.recipient)
	if err != nil {
		return err
	}
	// A terminal opening delivery can be replayed after resolution was sent.
	// Never reopen a notification that has already completed its lifecycle.
	if link.OpenedAt.Valid || link.ResolvedAt.Valid {
		return nil
	}
	rule, chatName := s.route(alert.Kind)
	payload := alert
	parseMode := ""
	if alert.Kind == string(alertdomain.AlertKindGitRepositoryUnavailable) &&
		strings.TrimSpace(rule.Opened.Message) == "" {
		payload.ResourceID = html.EscapeString(alert.ResourceID)
		payload.Title = html.EscapeString(alert.Title)
		payload.Message = html.EscapeString(alert.Message)
		parseMode = telegramHTMLParseMode
	} else if alert.Kind == string(alertdomain.AlertKindSyncFailed) && strings.TrimSpace(rule.Opened.Message) == "" {
		payload = defaultSyncFailedPayload(alert)
		parseMode = telegramHTMLParseMode
	}
	notifier, err := s.notifier(alert.Kind, chatName, notifiers.TelegramOptions{
		Message: rule.AlertOpenedTemplate(alert.Kind), ParseMode: parseMode,
	})
	if err != nil {
		return err
	}
	receipt, err := notifier.Notify(ctx, notifiers.Message{
		Payload: payload, Actions: s.actionBuilder.Alert(alert.ID), Action: notifiers.ActionSend,
	})
	if err != nil {
		return err
	}
	return s.store.MarkOpened(ctx, alert.ID, s.recipient, receipt, s.now())
}

func (s *Subscriber) resolved(ctx context.Context, event *events.AlertResolved) error {
	alert := event.Alert
	link, deliver, err := s.resolutionLink(ctx, event)
	if err != nil {
		return err
	}
	if !deliver {
		return nil
	}
	if link.ResolvedAt.Valid {
		return nil
	}
	rule, chatName := s.route(alert.Kind)
	payload := alert
	parseMode := ""
	if alert.Kind == string(alertdomain.AlertKindGitRepositoryUnavailable) &&
		strings.TrimSpace(rule.Resolved.Message) == "" {
		payload.ResourceID = html.EscapeString(alert.ResourceID)
		parseMode = telegramHTMLParseMode
	}
	action := notifiers.ActionSend
	if link.OpenedMessageID.Valid {
		action = notifiers.Action(rule.AlertResolvedAction())
	}
	options := notifiers.TelegramOptions{
		Message: rule.AlertResolvedTemplate(alert.Kind), ParseMode: parseMode,
	}
	notifier, err := s.notifier(alert.Kind, chatName, options)
	if err != nil {
		return err
	}
	receipt, err := notifier.Notify(ctx, notifiers.Message{
		Payload: payload, Actions: s.actionBuilder.Alert(alert.ID),
		Action: action, TargetMessageID: link.OpenedMessageID.Int64,
	})
	if err != nil {
		return err
	}
	return s.store.MarkResolved(ctx, alert.ID, s.recipient, receipt, s.now())
}

func (s *Subscriber) resolutionLink(
	ctx context.Context, event *events.AlertResolved,
) (MessageLink, bool, error) {
	link, err := s.store.Get(ctx, event.Alert.ID, s.recipient)
	if err == nil {
		return link, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return MessageLink{}, false, err
	}
	deliver, err := s.shouldResolveWithoutLink(ctx, event)
	if err != nil || !deliver {
		return MessageLink{}, deliver, err
	}
	if err = s.store.Ensure(ctx, event.Alert.ID, s.recipient); err != nil {
		return MessageLink{}, false, err
	}
	link, err = s.store.Get(ctx, event.Alert.ID, s.recipient)
	return link, err == nil, err
}

func (s *Subscriber) shouldResolveWithoutLink(ctx context.Context, event *events.AlertResolved) (bool, error) {
	openingRecipients, openingPending, err := s.outbox.AlertOpeningRecipients(ctx, event.Alert.ID)
	if err != nil {
		return false, err
	}
	if openingPending {
		return containsRecipient(openingRecipients, s.recipient), nil
	}
	hasLinks, err := s.store.HasAny(ctx, event.Alert.ID)
	if err != nil {
		return false, err
	}
	return !hasLinks && containsRecipient(event.Recipients, s.recipient), nil
}

func containsRecipient(recipients []events.AlertRecipient, target events.AlertRecipient) bool {
	for _, recipient := range recipients {
		if recipient == target {
			return true
		}
	}
	return false
}

func (s *Subscriber) route(kind string) (config.TelegramAlertChannel, string) {
	rules := s.spec.AlertTelegramRoutes(kind)
	chats := s.spec.Messengers.Telegram.Chats
	for _, rule := range rules {
		for _, name := range (config.TelegramChannel{Chats: rule.Chats}).ChatNames() {
			chat := chats[name]
			if chat.ID == s.recipient.ChatID && chat.ThreadID == s.recipient.ThreadID {
				return rule, name
			}
		}
	}
	// A persisted recipient may still be configured under a different route.
	var chatName string
	for name, chat := range chats {
		if chat.ID == s.recipient.ChatID && chat.ThreadID == s.recipient.ThreadID &&
			(chatName == "" || name < chatName) {
			chatName = name
		}
	}
	if len(rules) > 0 {
		return rules[0], chatName
	}
	return config.TelegramAlertChannel{}, chatName
}

func (s *Subscriber) notifier(kind, chatName string, options notifiers.TelegramOptions) (notifiers.Notifier, error) {
	telegram := s.spec.Messengers.Telegram
	if s.spec.TelegramBotIdentity() != s.recipient.BotIdentity {
		return nil, fmt.Errorf("telegram credentials unavailable for alert recipient")
	}
	options.ChatThreadID = s.recipient.ThreadID
	options.Retries = telegram.Retries
	options.SOCKS5Address = telegram.Proxy.SOCKS5.Address.Value
	publisher := s.publisher
	if kind == string(alertdomain.AlertKindMessengerUnavailable) ||
		kind == string(alertdomain.AlertKindMessengerMisconfigured) {
		// Messenger health alerts cannot create or resolve other messenger health alerts.
		publisher = &dispatcher.NopDispatcher{}
	}
	return s.newNotifier(
		chatName, string(telegram.BotToken.Content), s.recipient.ChatID, publisher, options,
	)
}

func defaultSyncFailedPayload(alert events.AlertSnapshot) events.AlertSnapshot {
	header := "🚨 " + alert.Title + "\n\nStack: " + alert.ResourceID + "\n\nError:\n"
	available := telegramMessageLimit - telegramTextLength(header)
	alert.Title = html.EscapeString(alert.Title)
	alert.ResourceID = html.EscapeString(alert.ResourceID)
	alert.Message = html.EscapeString(truncateTelegramText(alert.Message, available, syncFailedErrorTruncated))
	return alert
}

func truncateTelegramText(value string, limit int, suffix string) string {
	if limit <= 0 {
		return ""
	}
	if telegramTextLength(value) <= limit {
		return value
	}
	suffixLength := telegramTextLength(suffix)
	if limit <= suffixLength {
		return takeTelegramText(suffix, limit)
	}
	return takeTelegramText(value, limit-suffixLength) + suffix
}

func takeTelegramText(value string, limit int) string {
	result := make([]rune, 0, len([]rune(value)))
	length := 0
	for _, character := range value {
		characterLength := utf16.RuneLen(character)
		if length+characterLength > limit {
			break
		}
		result = append(result, character)
		length += characterLength
	}
	return string(result)
}

func telegramTextLength(value string) int {
	length := 0
	for _, character := range value {
		length += utf16.RuneLen(character)
	}
	return length
}
