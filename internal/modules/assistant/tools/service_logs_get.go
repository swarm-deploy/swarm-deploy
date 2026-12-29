package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

const (
	defaultServiceLogsLimit = 200
	maxServiceLogsLimit     = 1000
)

// GetServiceLogs returns recent log lines from a stack service.
type GetServiceLogs struct {
	linkTraces    bool
	logsInspector swarm.ServiceManager
}

type getServiceLogsRequest struct {
	Mode        string `json:"mode"`
	StackName   string `json:"stack_name"`
	ServiceName string `json:"service_name"`
	Limit       *int   `json:"limit"`
	Since       string `json:"since"`
	Until       string `json:"until"`
}

// NewGetServiceLogs creates service_logs_get component.
func NewGetServiceLogs(logsInspector swarm.ServiceManager) *GetServiceLogs {
	return &GetServiceLogs{
		logsInspector: logsInspector,
	}
}

// Definition returns tool metadata visible to the model.
func (g *GetServiceLogs) Definition() routing.ToolDefinition {
	limitDescription := fmt.Sprintf(
		"Inspect 1 to %d recent lines before grouping. Defaults to %d.",
		maxServiceLogsLimit,
		defaultServiceLogsLimit,
	)

	return routing.ToolDefinition{
		Name:     config.AssistantToolNameServiceLogsGet,
		Tier:     routing.ToolTierCore,
		Category: "services",
		Description: "Summarize service logs. Look for HTTP response codes, request durations and trace IDs " +
			"when logged. Use raw for individual lines.",
		IncidentInvestigation: true,
		ParametersJSONSchema: map[string]any{
			"type": "object",
			"required": []string{
				"stack_name",
				"service_name",
			},
			"properties": map[string]any{
				"mode": logModeSchema(),
				"stack_name": map[string]any{
					"type":        "string",
					"description": "Docker Swarm stack name.",
				},
				"service_name": map[string]any{
					"type":        "string",
					"description": "Service name inside the stack.",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": limitDescription,
					"default":     defaultServiceLogsLimit,
					"minimum":     1,
					"maximum":     maxServiceLogsLimit,
				},
				"since": map[string]any{
					"type":        "string",
					"format":      "date-time",
					"description": "Optional lower time bound (RFC3339/RFC3339Nano).",
				},
				"until": map[string]any{
					"type":        "string",
					"format":      "date-time",
					"description": "Optional upper time bound (RFC3339/RFC3339Nano). Use next_until from previous page.",
				},
			},
		},
		Request: getServiceLogsRequest{},
	}
}

// Execute runs service_logs_get tool.
func (g *GetServiceLogs) Execute(ctx context.Context, request routing.Request) (routing.Response, error) {
	parsedRequest, err := convertRequestPayload[getServiceLogsRequest](request.Payload)
	if err != nil {
		return routing.Response{}, err
	}

	params, err := parseGetServiceLogsParams(parsedRequest)
	if err != nil {
		return routing.Response{}, err
	}

	queryOptions := swarm.ServiceLogsOptions{
		Limit: params.Limit + 1,
		Since: params.Since,
		Until: params.Until,
	}
	if params.Until != nil {
		exclusiveUntil := params.Until.Add(-time.Nanosecond)
		queryOptions.Until = &exclusiveUntil
	}

	result, err := g.logsInspector.Logs(ctx, swarm.NewServiceReference(params.StackName, params.ServiceName), queryOptions)
	if err != nil {
		return routing.Response{}, err
	}

	return serviceLogsResponse(result, params, parsedRequest.Mode == logModeRaw, g.linkTraces)
}

func serviceLogsResponse(
	result swarm.ServiceLogsResult, params getServiceLogsParams, raw, linkTraces bool,
) (routing.Response, error) {
	logs := result.Lines
	hasMore := len(logs) > params.Limit
	if hasMore {
		logs = logs[1:]
	}
	hasMore = hasMore || result.Truncated
	var pageTruncated, partialTimestamp bool
	if raw {
		logs, pageTruncated = rawServiceLogPage(logs)
		logs, partialTimestamp = alignRawLogPage(result.Lines, logs)
		hasMore = hasMore || len(logs) < len(result.Lines)
	}

	nextUntil := ""
	if hasMore && len(logs) > 0 {
		oldestLogTimestamp, parseErr := parseLogTimestamp(logs[0])
		if parseErr != nil {
			return routing.Response{}, fmt.Errorf("parse oldest log timestamp: %w", parseErr)
		}

		nextUntil = oldestLogTimestamp.Format(time.RFC3339Nano)
	}

	payload := struct {
		// StackName is a target stack name.
		StackName string `json:"stack_name"`

		// ServiceName is a target service name.
		ServiceName string `json:"service_name"`

		// Summary groups the selected page before applying the model output limit.
		Summary *logSummary `json:"summary,omitempty"`
		// Logs contains latest service log lines in raw mode.
		Logs []string `json:"logs,omitempty"`

		// Count is the number of lines selected before grouping.
		Count int `json:"count"`

		// AppliedSince is an applied lower time boundary.
		AppliedSince string `json:"applied_since,omitempty"`

		// AppliedUntil is an applied upper time boundary.
		AppliedUntil string `json:"applied_until,omitempty"`

		// HasMore reports whether there are older logs in selected window.
		HasMore bool `json:"has_more"`

		// NextUntil is a cursor for the next page of older logs.
		NextUntil string `json:"next_until,omitempty"`

		// Truncated reports that a limit omitted part of the selected logs.
		Truncated bool `json:"truncated"`

		// TruncationReason identifies why the selected logs are incomplete.
		TruncationReason string `json:"truncation_reason,omitempty"`

		// AppliedByteLimit is the decoded log byte budget applied by the Docker adapter.
		AppliedByteLimit int `json:"applied_byte_limit"`
	}{
		StackName:        params.StackName,
		ServiceName:      params.ServiceName,
		Count:            len(logs),
		AppliedSince:     formatTimePointer(params.Since),
		AppliedUntil:     formatTimePointer(params.Until),
		HasMore:          hasMore,
		NextUntil:        nextUntil,
		Truncated:        result.Truncated,
		AppliedByteLimit: result.AppliedByteLimit,
	}
	if raw {
		payload.Logs = logs
	} else {
		payload.Summary, pageTruncated = summarizeLogs(parseServiceLogEntries(logs), linkTraces)
	}
	if pageTruncated {
		payload.Truncated = true
		payload.TruncationReason = "output_limit"
	}
	if result.Truncated {
		payload.TruncationReason = "byte_limit"
	}
	if partialTimestamp {
		payload.Truncated = true
		payload.TruncationReason = "partial_timestamp"
	}

	return routing.Response{Payload: payload}, nil
}

// The exclusive cursor skips every line at its timestamp. Defer a split group to the
// next page unless it fills the entire page, in which case report the gap explicitly.
func alignRawLogPage(lines, page []string) ([]string, bool) {
	start := len(lines) - len(page)
	if start == 0 || len(page) == 0 {
		return page, false
	}
	previous, err := parseLogTimestamp(lines[start-1])
	if err != nil {
		return page, false
	}
	for i, line := range page {
		at, parseErr := parseLogTimestamp(line)
		if parseErr != nil || !at.Equal(previous) {
			return page[i:], false
		}
	}
	return page, true
}

func parseServiceLogEntries(lines []string) []logparser.Entry {
	parser := logparser.NewParser()
	entries := make([]logparser.Entry, 0, len(lines))
	for _, line := range lines {
		at, err := parseLogTimestamp(line)
		if err == nil {
			_, line, _ = strings.Cut(line, " ")
		}
		entries = append(entries, parser.Parse(logparser.RawEntry{Timestamp: at, Message: line}))
	}
	return entries
}

type getServiceLogsParams struct {
	StackName   string
	ServiceName string
	Limit       int
	Since       *time.Time
	Until       *time.Time
}

func parseGetServiceLogsParams(request getServiceLogsRequest) (getServiceLogsParams, error) {
	if err := validateLogMode(request.Mode); err != nil {
		return getServiceLogsParams{}, err
	}
	stackName := strings.TrimSpace(request.StackName)
	if stackName == "" {
		return getServiceLogsParams{}, fmt.Errorf("stack_name is required")
	}

	serviceName := strings.TrimSpace(request.ServiceName)
	if serviceName == "" {
		return getServiceLogsParams{}, fmt.Errorf("service_name is required")
	}

	limit, err := parseServiceLogsLimit(request.Limit)
	if err != nil {
		return getServiceLogsParams{}, err
	}

	sinceValue, hasSince, err := parseRFC3339TimestampParam(request.Since, "since")
	if err != nil {
		return getServiceLogsParams{}, err
	}
	var since *time.Time
	if hasSince {
		since = &sinceValue
	}

	untilValue, hasUntil, err := parseRFC3339TimestampParam(request.Until, "until")
	if err != nil {
		return getServiceLogsParams{}, err
	}
	var until *time.Time
	if hasUntil {
		until = &untilValue
	}

	if since != nil && until != nil && since.After(*until) {
		return getServiceLogsParams{}, fmt.Errorf("since must be before or equal to until")
	}

	return getServiceLogsParams{
		StackName:   stackName,
		ServiceName: serviceName,
		Limit:       limit,
		Since:       since,
		Until:       until,
	}, nil
}

func parseServiceLogsLimit(limit *int) (int, error) {
	if limit == nil {
		return defaultServiceLogsLimit, nil
	}

	parsed := *limit
	if parsed <= 0 {
		return 0, fmt.Errorf("limit must be > 0")
	}
	if parsed > maxServiceLogsLimit {
		return 0, fmt.Errorf("limit must be <= %d", maxServiceLogsLimit)
	}

	return parsed, nil
}

func parseRFC3339TimestampParam(value string, fieldName string) (time.Time, bool, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false, nil
	}

	parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}, false, fmt.Errorf("%s must be RFC3339/RFC3339Nano timestamp", fieldName)
	}

	return parsed.UTC(), true, nil
}

func parseLogTimestamp(logLine string) (time.Time, error) {
	trimmed := strings.TrimSpace(logLine)
	if trimmed == "" {
		return time.Time{}, fmt.Errorf("log line is empty")
	}

	timestampToken := trimmed
	if separatorIndex := strings.IndexByte(trimmed, ' '); separatorIndex > 0 {
		timestampToken = trimmed[:separatorIndex]
	}

	parsed, err := time.Parse(time.RFC3339Nano, timestampToken)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid timestamp %q", timestampToken)
	}

	return parsed.UTC(), nil
}

func formatTimePointer(value *time.Time) string {
	if value == nil {
		return ""
	}

	return value.UTC().Format(time.RFC3339Nano)
}
