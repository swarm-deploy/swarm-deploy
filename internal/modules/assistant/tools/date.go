package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

// Date returns current time for the requested timezone.
type Date struct {
	now             func() time.Time
	defaultLocation *time.Location
}

type dateRequest struct {
	Timezone string `json:"timezone"`
}

// NewDate creates date component with an explicit default timezone.
func NewDate(defaultLocation *time.Location) *Date {
	return &Date{
		now:             time.Now,
		defaultLocation: defaultLocation,
	}
}

// Definition returns tool metadata visible to the model.
func (d *Date) Definition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name:     config.AssistantToolNameDate,
		Category: "platform",
		Description: fmt.Sprintf(
			"Returns current time in the configured system.timezone (%s) by default. "+
				"Call before interpreting relative dates such as today, yesterday, this morning, after midnight, "+
				"or weekdays. Pass timezone only when the user explicitly requests a different IANA timezone.",
			d.defaultLocation.String(),
		),
		ParametersJSONSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"timezone": map[string]any{
					"type":        "string",
					"description": "Optional IANA timezone name, for example Europe/Moscow.",
				},
			},
		},
		Request: dateRequest{},
	}
}

// Execute runs date tool.
func (d *Date) Execute(_ context.Context, request routing.Request) (routing.Response, error) {
	parsedRequest, err := convertRequestPayload[dateRequest](request.Payload)
	if err != nil {
		return routing.Response{}, err
	}

	location, err := d.currentTimeLocation(parsedRequest.Timezone)
	if err != nil {
		return routing.Response{}, err
	}

	currentTime := d.now().In(location)
	weekdayISO := int(currentTime.Weekday())
	if weekdayISO == 0 {
		weekdayISO = 7
	}

	payload := struct {
		Time       string `json:"time"`
		Unix       int64  `json:"unix"`
		Timezone   string `json:"timezone"`
		Weekday    string `json:"weekday"`
		WeekdayISO int    `json:"weekdayIso"`
	}{
		Time:       currentTime.Format(time.RFC3339),
		Unix:       currentTime.Unix(),
		Timezone:   location.String(),
		Weekday:    currentTime.Weekday().String(),
		WeekdayISO: weekdayISO,
	}

	return routing.Response{
		Payload: payload,
	}, nil
}

func (d *Date) currentTimeLocation(timezone string) (*time.Location, error) {
	timezone = strings.TrimSpace(timezone)
	if timezone == "" {
		return d.defaultLocation, nil
	}
	if timezone == "Local" {
		return nil, fmt.Errorf("load timezone %q: Local is not supported", timezone)
	}

	location, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, fmt.Errorf("load timezone %q: %w", timezone, err)
	}

	return location, nil
}
