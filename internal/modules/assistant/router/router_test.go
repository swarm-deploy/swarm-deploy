package router

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/provider"
)

func TestRouterAddsInstallationTemporalContextToSystemInstruction(t *testing.T) {
	testCases := []struct {
		name            string
		timezone        string
		now             time.Time
		expectedCurrent string
	}{
		{
			name:            "UTC",
			timezone:        "UTC",
			now:             time.Date(2026, time.November, 30, 1, 30, 0, 0, time.UTC),
			expectedCurrent: "2026-11-30T01:30:00Z",
		},
		{
			name:            "Moscow",
			timezone:        "Europe/Moscow",
			now:             time.Date(2026, time.November, 29, 22, 30, 0, 0, time.UTC),
			expectedCurrent: "2026-11-30T01:30:00+03:00",
		},
		{
			name:            "Amsterdam winter",
			timezone:        "Europe/Amsterdam",
			now:             time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC),
			expectedCurrent: "2026-01-15T13:00:00+01:00",
		},
		{
			name:            "Amsterdam summer",
			timezone:        "Europe/Amsterdam",
			now:             time.Date(2026, time.July, 15, 12, 0, 0, 0, time.UTC),
			expectedCurrent: "2026-07-15T14:00:00+02:00",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			location, err := time.LoadLocation(testCase.timezone)
			require.NoError(t, err)
			completer := &recordingCompleter{response: provider.Response{
				Content: `{"route":"platform","capabilities":[],"operation":null}`,
			}}
			router := New(completer, "test-model", location)
			nowCalls := 0
			router.now = func() time.Time {
				nowCalls++
				return testCase.now
			}

			_, err = router.Route(t.Context(), Request{
				Message: "pause prod/api",
				RecentHistory: []conversation.Turn{
					{Role: "user", Content: "history marker"},
					{Role: "assistant", Content: "history reply"},
				},
			})
			require.NoError(t, err)
			assert.Equal(t, 1, nowCalls, "one routing request must use one time snapshot")
			require.Len(t, completer.requests, 1)
			messages := completer.requests[0].Messages
			require.Len(t, messages, 4)
			assert.Equal(t, "system", messages[0].Role)
			assert.Contains(t, messages[0].Content, "Current installation time: "+testCase.expectedCurrent)
			assert.Contains(t, messages[0].Content, "Installation timezone: "+testCase.timezone)
			for _, message := range messages[1:] {
				assert.NotContains(t, message.Content, "Current installation time:")
				assert.NotContains(t, message.Content, "Installation timezone:")
			}
			assert.Equal(t, "history marker", messages[1].Content)
			assert.Equal(t, "history reply", messages[2].Content)
			assert.Equal(t, "pause prod/api", messages[3].Content)
		})
	}
}

func TestDecodePauseExpirationIntent(t *testing.T) {
	testCases := []struct {
		name            string
		content         string
		expectedType    OperationType
		expectedInstant *time.Time
		expectedOffset  string
	}{
		{
			name:            "absolute UTC",
			content:         `{"route":"services","operation":{"type":"sync_pause_set","expires_at":"2026-11-30T15:00:00Z"}}`,
			expectedType:    OperationSyncPauseSet,
			expectedInstant: timePointer(time.Date(2026, time.November, 30, 15, 0, 0, 0, time.UTC)),
			expectedOffset:  "2026-11-30T15:00:00Z",
		},
		{
			name:            "absolute offset",
			content:         `{"route":"services","operation":{"type":"sync_pause_set","expires_at":"2026-11-30T18:00:00+03:00"}}`,
			expectedType:    OperationSyncPauseSet,
			expectedInstant: timePointer(time.Date(2026, time.November, 30, 15, 0, 0, 0, time.UTC)),
			expectedOffset:  "2026-11-30T18:00:00+03:00",
		},
		{
			name:         "no expiration",
			content:      `{"route":"services","operation":{"type":"sync_pause_set","expires_at":null}}`,
			expectedType: OperationSyncPauseSet,
		},
		{
			name:         "other operation",
			content:      `{"route":"services","operation":{"type":"service_restart_trigger","target":"prod/api"}}`,
			expectedType: OperationServiceRestart,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			decision, err := decodeRouteDecision(testCase.content)
			require.NoError(t, err)
			require.NotNil(t, decision.Operation)
			assert.Equal(t, testCase.expectedType, decision.Operation.Type)
			if testCase.expectedInstant == nil {
				assert.Nil(t, decision.Operation.ExpiresAt)
				return
			}
			require.NotNil(t, decision.Operation.ExpiresAt)
			assert.True(t, decision.Operation.ExpiresAt.Equal(*testCase.expectedInstant))
			assert.Equal(t, testCase.expectedOffset, decision.Operation.ExpiresAt.Format(time.RFC3339))
		})
	}
}

func timePointer(value time.Time) *time.Time {
	return &value
}

type recordingCompleter struct {
	response provider.Response
	requests []provider.Request
}

func (c *recordingCompleter) Complete(_ context.Context, request provider.Request) (provider.Response, error) {
	c.requests = append(c.requests, request)
	return c.response, nil
}
