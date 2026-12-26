package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"go.yaml.in/yaml/v3"
)

func TestNotificationButtonsAreNotConfigurable(t *testing.T) {
	for _, testCase := range []struct {
		name, payload string
		target        any
	}{
		{name: "event", payload: "buttons: [{text: Open, url: https://example.com}]", target: &TelegramChannel{}},
		{name: "alert", payload: "buttons: [{text: Open, url: https://example.com}]", target: &AlertMessageSpec{}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			decoder := yaml.NewDecoder(strings.NewReader(testCase.payload))
			decoder.KnownFields(true)
			require.ErrorContains(t, decoder.Decode(testCase.target), "field buttons not found")
		})
	}
}

func TestNotificationChatNames(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		want    []string
		wantErr bool
	}{
		{name: "single", yaml: "chats: deployments", want: []string{"deployments"}},
		{name: "multiple", yaml: "chats: [default, deployments]", want: []string{"default", "deployments"}},
		{name: "missing", yaml: "message: hi", want: []string{"default"}},
		{name: "empty array", yaml: "chats: []", want: []string{}},
		{name: "numeric", yaml: "chats: 42", wantErr: true},
		{name: "mapping", yaml: "chats: {foo: bar}", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var rule TelegramChannel
			err := yaml.Unmarshal([]byte(tt.yaml), &rule)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, rule.ChatNames())
		})
	}
}

func TestNotificationEventRouteValidation(t *testing.T) {
	tests := []struct {
		name  string
		chats NotificationChatNames
		want  string
	}{
		{name: "default", chats: nil},
		{name: "single", chats: NotificationChatNames{"deployments"}},
		{name: "multiple", chats: NotificationChatNames{"default", "deployments"}},
		{name: "empty", chats: NotificationChatNames{}, want: "must not be empty"},
		{name: "duplicate", chats: NotificationChatNames{"default", "default"}, want: "duplicate"},
		{name: "unknown", chats: NotificationChatNames{"unknown"}, want: "unknown chat"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := NotificationSpec{
				Messengers: NotificationMessengersSpec{Telegram: NotificationTelegramSpec{
					Chats: map[string]NotificationChatSpec{
						"default":     {ID: "-1001"},
						"deployments": {ID: "-1002"},
					},
				}},
				Events: map[events.TypeName]NotificationEventRoutes{
					events.TypeNameDeploySuccess: {Telegram: []TelegramChannel{{Chats: tt.chats}}},
				},
			}
			errs := cfg.validate()
			if tt.want == "" {
				assert.NotContains(t, joinNotificationErrors(errs), "chats")
			} else {
				assert.Contains(t, joinNotificationErrors(errs), tt.want)
			}
		})
	}
}

func joinNotificationErrors(errs []error) string {
	var result string
	for _, err := range errs {
		result += err.Error() + "\n"
	}
	return result
}

func TestNotificationEventsRejectInternalSynchronizationFailures(t *testing.T) {
	cfg := NotificationSpec{
		Events: map[events.TypeName]NotificationEventRoutes{
			events.TypeNameDeployFailed: {},
			"SyncFailed":                {},
		},
	}

	errs := joinNotificationErrors(cfg.validate())
	assert.Contains(t, errs, "DeployFailed")
	assert.Contains(t, errs, "SyncFailed")
}

func TestStackDeletionNotificationRoutes(t *testing.T) {
	var cfg NotificationSpec
	assert.Empty(t, cfg.Events[events.TypeNameStackDeletionPending].Telegram)
	assert.Len(t, cfg.AlertTelegramRoutes("stack_deletion_failed"), 1)
	cfg.Events = map[events.TypeName]NotificationEventRoutes{
		events.TypeNameStackDeletionFailed: {Telegram: []TelegramChannel{{}}},
	}
	assert.Empty(t, cfg.AlertTelegramRoutes("stack_deletion_failed"))
	assert.Len(t, cfg.AlertTelegramRoutes("sync_failed"), 1)
}
