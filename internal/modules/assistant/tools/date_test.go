package tools

import (
	"context"
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

type datePayload struct {
	Time       string `json:"time"`
	Unix       int64  `json:"unix"`
	Timezone   string `json:"timezone"`
	Weekday    string `json:"weekday"`
	WeekdayISO int    `json:"weekdayIso"`
}

func TestDateExecuteDefaultUTC(t *testing.T) {
	source := time.Date(2026, time.March, 27, 10, 15, 30, 0, time.FixedZone("UTC+03", 3*60*60))
	tool := NewDate(time.UTC)
	tool.now = func() time.Time { return source }

	payload := executeDate(t, tool, dateRequest{})

	assert.Equal(t, "2026-03-27T07:15:30Z", payload.Time, "unexpected time")
	assert.Equal(t, source.Unix(), payload.Unix, "unexpected unix")
	assert.Equal(t, "UTC", payload.Timezone, "unexpected timezone")
	assert.Equal(t, "Friday", payload.Weekday, "unexpected weekday")
	assert.Equal(t, 5, payload.WeekdayISO, "unexpected weekday iso")
}

func TestDateExecuteConfiguredTimezoneAcrossCalendarBoundary(t *testing.T) {
	source := time.Date(2026, time.November, 29, 21, 30, 0, 0, time.UTC)
	location, err := time.LoadLocation("Europe/Moscow")
	require.NoError(t, err)
	tool := NewDate(location)
	tool.now = func() time.Time { return source }

	payload := executeDate(t, tool, dateRequest{})

	assert.Equal(t, "2026-11-30T00:30:00+03:00", payload.Time, "unexpected time")
	assert.Equal(t, source.Unix(), payload.Unix, "unexpected unix")
	assert.Equal(t, "Europe/Moscow", payload.Timezone, "unexpected timezone")
	assert.Equal(t, "Monday", payload.Weekday, "unexpected weekday")
	assert.Equal(t, 1, payload.WeekdayISO, "unexpected weekday iso")
}

func TestDateExecuteConfiguredTimezoneWithDST(t *testing.T) {
	location, err := time.LoadLocation("Europe/Amsterdam")
	require.NoError(t, err)

	tests := []struct {
		name   string
		source time.Time
		want   string
	}{
		{name: "winter", source: time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC), want: "2026-01-15T13:00:00+01:00"},
		{name: "summer", source: time.Date(2026, time.July, 15, 12, 0, 0, 0, time.UTC), want: "2026-07-15T14:00:00+02:00"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			tool := NewDate(location)
			tool.now = func() time.Time { return testCase.source }

			payload := executeDate(t, tool, dateRequest{})

			assert.Equal(t, testCase.want, payload.Time, "unexpected time")
			assert.Equal(t, testCase.source.Unix(), payload.Unix, "unexpected unix")
			assert.Equal(t, "Europe/Amsterdam", payload.Timezone, "unexpected timezone")
		})
	}
}

func TestDateExecuteExplicitTimezoneOverridesConfiguredTimezone(t *testing.T) {
	source := time.Date(2026, time.November, 29, 21, 30, 0, 0, time.UTC)
	location, err := time.LoadLocation("Europe/Moscow")
	require.NoError(t, err)
	tool := NewDate(location)
	tool.now = func() time.Time { return source }

	payload := executeDate(t, tool, dateRequest{Timezone: "UTC"})

	assert.Equal(t, "2026-11-29T21:30:00Z", payload.Time, "unexpected time")
	assert.Equal(t, source.Unix(), payload.Unix, "unexpected unix")
	assert.Equal(t, "UTC", payload.Timezone, "unexpected timezone")
}

func TestDateExecuteInvalidTimezoneType(t *testing.T) {
	tool := NewDate(time.UTC)

	_, err := tool.Execute(context.Background(), routing.Request{
		Payload: map[string]any{
			"timezone": 123,
		},
	})
	require.Error(t, err, "expected timezone type error")
	assert.Contains(t, err.Error(), "request payload has unexpected type", "unexpected error")
}

func TestDateExecuteInvalidTimezone(t *testing.T) {
	tool := NewDate(time.UTC)
	for _, timezone := range []string{"Mars/Colony-1", "Local"} {
		t.Run(timezone, func(t *testing.T) {
			_, err := tool.Execute(context.Background(), routing.Request{
				Payload: dateRequest{Timezone: timezone},
			})
			require.Error(t, err, "expected timezone load error")
			assert.Contains(t, err.Error(), "load timezone", "unexpected error")
		})
	}
}

func TestDateDefinitionDescribesConfiguredTimezoneAndRelativeDates(t *testing.T) {
	location, err := time.LoadLocation("Europe/Moscow")
	require.NoError(t, err)

	description := NewDate(location).Definition().Description

	assert.Contains(t, description, "configured system.timezone (Europe/Moscow)")
	assert.Contains(t, description, "today, yesterday, this morning, after midnight")
	assert.Contains(t, description, "only when the user explicitly requests")
}

func executeDate(t *testing.T, tool *Date, request dateRequest) datePayload {
	t.Helper()
	response, err := tool.Execute(context.Background(), routing.Request{Payload: request})
	require.NoError(t, err, "execute date")

	encoded, err := json.Marshal(response.Payload)
	require.NoError(t, err, "encode response payload")
	var payload datePayload
	require.NoError(t, json.Unmarshal(encoded, &payload), "decode response payload")
	return payload
}
