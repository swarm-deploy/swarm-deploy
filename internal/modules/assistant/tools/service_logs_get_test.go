package tools

import (
	"context"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestGetServiceLogsExecuteAppliesTimePagination(t *testing.T) {
	ctrl := gomock.NewController(t)
	logInspector := swarm.NewMockServiceManager(ctrl)
	tool := NewGetServiceLogs(logInspector)

	expectedServiceRef := swarm.NewServiceReference("core", "api")
	expectedOptions := swarm.ServiceLogsOptions{
		Limit: 3,
	}
	logInspector.EXPECT().
		Logs(gomock.Any(), expectedServiceRef, expectedOptions).
		Return(swarm.ServiceLogsResult{
			Lines: []string{
				"2026-04-18T12:00:00Z stdout oldest",
				"2026-04-18T12:00:01Z stdout middle",
				"2026-04-18T12:00:02Z stdout latest",
			},
			AppliedByteLimit: 4 << 20,
		}, nil)

	response, err := tool.Execute(context.Background(), routing.Request{
		Payload: getServiceLogsRequest{
			Mode:        logModeRaw,
			StackName:   "core",
			ServiceName: "api",
			Limit:       intPointer(2),
		},
	})
	require.NoError(t, err, "execute service_logs_get")

	var payload struct {
		StackName        string   `json:"stack_name"`
		ServiceName      string   `json:"service_name"`
		Logs             []string `json:"logs"`
		Count            int      `json:"count"`
		AppliedSince     string   `json:"applied_since"`
		AppliedUntil     string   `json:"applied_until"`
		HasMore          bool     `json:"has_more"`
		NextUntil        string   `json:"next_until"`
		Truncated        bool     `json:"truncated"`
		AppliedByteLimit int      `json:"applied_byte_limit"`
	}

	encoded, err := json.Marshal(response.Payload)
	require.NoError(t, err, "encode response payload")
	require.NoError(t, json.Unmarshal(encoded, &payload), "decode response payload")

	assert.Equal(t, "core", payload.StackName, "unexpected stack name")
	assert.Equal(t, "api", payload.ServiceName, "unexpected service name")
	assert.Equal(t, []string{
		"2026-04-18T12:00:01Z stdout middle",
		"2026-04-18T12:00:02Z stdout latest",
	}, payload.Logs, "unexpected logs page")
	assert.Equal(t, 2, payload.Count, "unexpected log line count")
	assert.Empty(t, payload.AppliedSince, "unexpected applied_since")
	assert.Empty(t, payload.AppliedUntil, "unexpected applied_until")
	assert.True(t, payload.HasMore, "expected older logs availability")
	assert.Equal(t, "2026-04-18T12:00:01Z", payload.NextUntil, "unexpected next_until")
	assert.False(t, payload.Truncated, "logs must not be truncated")
	assert.Equal(t, 4<<20, payload.AppliedByteLimit, "unexpected byte limit")
}

func TestGetServiceLogsExecuteWithSinceUntil(t *testing.T) {
	ctrl := gomock.NewController(t)
	logInspector := swarm.NewMockServiceManager(ctrl)
	tool := NewGetServiceLogs(logInspector)

	var (
		actualServiceRef swarm.ServiceReference
		actualOptions    swarm.ServiceLogsOptions
	)
	logInspector.EXPECT().
		Logs(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(
			_ context.Context,
			serviceRef swarm.ServiceReference,
			options swarm.ServiceLogsOptions,
		) (swarm.ServiceLogsResult, error) {
			actualServiceRef = serviceRef
			actualOptions = options

			return swarm.ServiceLogsResult{
				Lines: []string{
					"2026-04-18T12:00:01Z stdout one",
				},
				AppliedByteLimit: 4 << 20,
			}, nil
		})

	response, err := tool.Execute(context.Background(), routing.Request{
		Payload: getServiceLogsRequest{
			StackName:   "core",
			ServiceName: "api",
			Since:       "2026-04-18T12:00:00+03:00",
			Until:       "2026-04-18T12:05:00+03:00",
			Limit:       intPointer(5),
		},
	})
	require.NoError(t, err, "execute service_logs_get with since/until")

	var payload struct {
		AppliedSince string `json:"applied_since"`
		AppliedUntil string `json:"applied_until"`
		HasMore      bool   `json:"has_more"`
		NextUntil    string `json:"next_until"`
	}
	encoded, err := json.Marshal(response.Payload)
	require.NoError(t, err, "encode response payload")
	require.NoError(t, json.Unmarshal(encoded, &payload), "decode response payload")

	assert.Equal(t, "2026-04-18T09:00:00Z", payload.AppliedSince, "unexpected applied since")
	assert.Equal(t, "2026-04-18T09:05:00Z", payload.AppliedUntil, "unexpected applied until")
	assert.False(t, payload.HasMore, "expected no older logs")
	assert.Empty(t, payload.NextUntil, "unexpected next_until")

	assert.Equal(t, swarm.NewServiceReference("core", "api"), actualServiceRef, "unexpected service ref")
	require.NotNil(t, actualOptions.Since, "since must be forwarded to inspector")
	require.NotNil(t, actualOptions.Until, "until must be forwarded to inspector")
	assert.Equal(
		t,
		"2026-04-18T09:00:00Z",
		actualOptions.Since.UTC().Format(time.RFC3339Nano),
		"unexpected inspector since",
	)
	assert.Equal(
		t,
		"2026-04-18T09:04:59.999999999Z",
		actualOptions.Until.UTC().Format(time.RFC3339Nano),
		"unexpected exclusive inspector until",
	)
	assert.Equal(t, 6, actualOptions.Limit, "unexpected inspector limit")
}

func TestGetServiceLogsExecuteReportsByteTruncation(t *testing.T) {
	ctrl := gomock.NewController(t)
	logInspector := swarm.NewMockServiceManager(ctrl)
	tool := NewGetServiceLogs(logInspector)

	logInspector.EXPECT().
		Logs(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(swarm.ServiceLogsResult{
			Lines: []string{
				"2026-04-18T12:00:01Z stdout oldest retained",
				"2026-04-18T12:00:02Z stdout latest",
			},
			Truncated:        true,
			AppliedByteLimit: 4 << 20,
		}, nil)

	response, err := tool.Execute(context.Background(), routing.Request{
		Payload: getServiceLogsRequest{
			StackName:   "core",
			ServiceName: "api",
			Limit:       intPointer(5),
		},
	})
	require.NoError(t, err, "execute truncated service_logs_get")

	var payload struct {
		HasMore          bool   `json:"has_more"`
		NextUntil        string `json:"next_until"`
		Truncated        bool   `json:"truncated"`
		TruncationReason string `json:"truncation_reason"`
		AppliedByteLimit int    `json:"applied_byte_limit"`
	}
	encoded, err := json.Marshal(response.Payload)
	require.NoError(t, err, "encode response payload")
	require.NoError(t, json.Unmarshal(encoded, &payload), "decode response payload")

	assert.True(t, payload.HasMore, "truncation must report older logs availability")
	assert.Equal(t, "2026-04-18T12:00:01Z", payload.NextUntil, "unexpected next_until")
	assert.True(t, payload.Truncated, "expected truncation marker")
	assert.Equal(t, "byte_limit", payload.TruncationReason, "unexpected truncation reason")
	assert.Equal(t, 4<<20, payload.AppliedByteLimit, "unexpected byte limit")
}

func TestGetServiceLogsExecuteRequiresStackName(t *testing.T) {
	ctrl := gomock.NewController(t)
	tool := NewGetServiceLogs(swarm.NewMockServiceManager(ctrl))

	_, err := tool.Execute(context.Background(), routing.Request{
		Payload: getServiceLogsRequest{
			ServiceName: "api",
		},
	})
	require.Error(t, err, "expected stack_name required error")
	assert.Contains(t, err.Error(), "stack_name is required", "unexpected error")
}

func TestGetServiceLogsExecuteRequiresServiceName(t *testing.T) {
	ctrl := gomock.NewController(t)
	tool := NewGetServiceLogs(swarm.NewMockServiceManager(ctrl))

	_, err := tool.Execute(context.Background(), routing.Request{
		Payload: getServiceLogsRequest{
			StackName: "core",
		},
	})
	require.Error(t, err, "expected service_name required error")
	assert.Contains(t, err.Error(), "service_name is required", "unexpected error")
}

func TestGetServiceLogsExecuteFailsOnInvalidLimit(t *testing.T) {
	ctrl := gomock.NewController(t)
	tool := NewGetServiceLogs(swarm.NewMockServiceManager(ctrl))

	_, err := tool.Execute(context.Background(), routing.Request{
		Payload: getServiceLogsRequest{
			StackName:   "core",
			ServiceName: "api",
			Limit:       intPointer(0),
		},
	})
	require.Error(t, err, "expected invalid limit error")
	assert.Contains(t, err.Error(), "limit must be > 0", "unexpected error")
}

func TestGetServiceLogsExecuteFailsWhenLimitIsTooHigh(t *testing.T) {
	ctrl := gomock.NewController(t)
	tool := NewGetServiceLogs(swarm.NewMockServiceManager(ctrl))

	_, err := tool.Execute(context.Background(), routing.Request{
		Payload: getServiceLogsRequest{
			StackName:   "core",
			ServiceName: "api",
			Limit:       intPointer(maxServiceLogsLimit + 1),
		},
	})
	require.Error(t, err, "expected too high limit error")
	assert.Contains(t, err.Error(), "limit must be <=", "unexpected error")
}

func TestGetServiceLogsExecuteFailsOnInvalidSince(t *testing.T) {
	ctrl := gomock.NewController(t)
	tool := NewGetServiceLogs(swarm.NewMockServiceManager(ctrl))

	_, err := tool.Execute(context.Background(), routing.Request{
		Payload: getServiceLogsRequest{
			StackName:   "core",
			ServiceName: "api",
			Since:       "invalid",
		},
	})
	require.Error(t, err, "expected invalid since error")
	assert.Contains(t, err.Error(), "since must be RFC3339/RFC3339Nano timestamp", "unexpected error")
}

func TestGetServiceLogsExecuteFailsWhenSinceAfterUntil(t *testing.T) {
	ctrl := gomock.NewController(t)
	tool := NewGetServiceLogs(swarm.NewMockServiceManager(ctrl))

	_, err := tool.Execute(context.Background(), routing.Request{
		Payload: getServiceLogsRequest{
			StackName:   "core",
			ServiceName: "api",
			Since:       "2026-04-18T12:10:00Z",
			Until:       "2026-04-18T12:00:00Z",
		},
	})
	require.Error(t, err, "expected invalid time window error")
	assert.Contains(t, err.Error(), "since must be before or equal to until", "unexpected error")
}

func TestGetServiceLogsExecuteFailsWhenOldestLogHasNoTimestamp(t *testing.T) {
	ctrl := gomock.NewController(t)
	logInspector := swarm.NewMockServiceManager(ctrl)
	tool := NewGetServiceLogs(logInspector)

	logInspector.EXPECT().
		Logs(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(swarm.ServiceLogsResult{Lines: []string{
			"2026-04-18T12:00:00Z stdout older",
			"broken-log-line",
		}}, nil)

	_, err := tool.Execute(context.Background(), routing.Request{
		Payload: getServiceLogsRequest{
			StackName:   "core",
			ServiceName: "api",
			Limit:       intPointer(1),
		},
	})
	require.Error(t, err, "expected invalid oldest timestamp error")
	assert.Contains(t, err.Error(), "parse oldest log timestamp", "unexpected error")
}

func TestGetServiceLogsExecuteReturnsInspectorError(t *testing.T) {
	ctrl := gomock.NewController(t)
	logInspector := swarm.NewMockServiceManager(ctrl)
	tool := NewGetServiceLogs(logInspector)

	logInspector.EXPECT().
		Logs(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(swarm.ServiceLogsResult{}, assert.AnError)

	_, err := tool.Execute(context.Background(), routing.Request{
		Payload: getServiceLogsRequest{
			StackName:   "core",
			ServiceName: "api",
		},
	})
	require.Error(t, err, "expected inspector error")
	assert.ErrorIs(t, err, assert.AnError, "unexpected inspector error")
}

func TestServiceLogsSummaryUsesDockerCursorBeforeGrouping(t *testing.T) {
	t.Parallel()
	source := swarm.NewMockServiceManager(gomock.NewController(t))
	lines := []string{
		"2026-04-18T12:00:00Z older",
		`2026-04-18T12:00:01Z {"msg":"ready","request_id":"1","time":"2026-04-18T11:00:00Z"}`,
		`2026-04-18T12:00:02Z {"msg":"failed","level":"error","error":"timeout"}`,
		`2026-04-18T12:00:03Z {"msg":"ready","request_id":"3"}`,
	}
	source.EXPECT().Logs(gomock.Any(), swarm.NewServiceReference("core", "api"), swarm.ServiceLogsOptions{Limit: 4}).
		Return(swarm.ServiceLogsResult{Lines: lines}, nil)
	response, err := NewGetServiceLogs(source).Execute(t.Context(), routing.Request{Payload: getServiceLogsRequest{
		StackName: "core", ServiceName: "api", Limit: intPointer(3),
	}})
	require.NoError(t, err)
	data, err := json.Marshal(response.Payload)
	require.NoError(t, err)
	var payload struct {
		Summary   logSummary `json:"summary"`
		Count     int        `json:"count"`
		NextUntil string     `json:"next_until"`
	}
	require.NoError(t, json.Unmarshal(data, &payload))
	assert.NotContains(t, string(data), `"logs":`)
	assert.Equal(t, 3, payload.Count)
	assert.Equal(t, "2026-04-18T12:00:01Z", payload.NextUntil)
	require.Len(t, payload.Summary.Groups, 2)
	assert.Contains(t, payload.Summary.Groups[0].Example, "timeout")
	assert.Equal(t, 2, payload.Summary.Groups[1].Count)
	assert.Equal(t, `{"msg":"ready","request_id":"3"}`, payload.Summary.Groups[1].Example)
}

func TestServiceLogsRawOutputLimit(t *testing.T) {
	t.Parallel()
	source := swarm.NewMockServiceManager(gomock.NewController(t))
	source.EXPECT().Logs(gomock.Any(), gomock.Any(), gomock.Any()).Return(swarm.ServiceLogsResult{Lines: []string{
		"2026-04-18T12:00:01Z older",
		"2026-04-18T12:00:02Z " + strings.Repeat("<", maxRawServiceLogBytes),
	}}, nil)
	response, err := NewGetServiceLogs(source).Execute(t.Context(), routing.Request{Payload: getServiceLogsRequest{
		StackName: "core", ServiceName: "api", Mode: logModeRaw,
	}})
	require.NoError(t, err)
	data, err := json.Marshal(response.Payload, jsonv1.DefaultOptionsV1())
	require.NoError(t, err)
	var payload struct {
		Logs      []string `json:"logs"`
		Truncated bool     `json:"truncated"`
		NextUntil string   `json:"next_until"`
	}
	require.NoError(t, json.Unmarshal(data, &payload))
	require.Len(t, payload.Logs, 1)
	assert.True(t, payload.Truncated)
	assert.Equal(t, "2026-04-18T12:00:02Z", payload.NextUntil)
	assert.Contains(t, payload.Logs[0], "[truncated]")
	assert.NotContains(t, string(data), `"summary":`)
}

func TestServiceLogsRawTimestampBoundary(t *testing.T) {
	t.Parallel()
	const older = "2026-04-18T12:00:01Z "
	const newest = "2026-04-18T12:00:02Z "
	for _, tc := range []struct {
		name   string
		limit  int
		lines  []string
		reason string
	}{
		{
			name:  "byte limit defers the entire timestamp",
			limit: 3,
			lines: []string{
				older + strings.Repeat("a", 6000),
				older + strings.Repeat("b", 6000),
				newest + strings.Repeat("c", 6000),
			},
			reason: "output_limit",
		},
		{
			name:  "line limit defers the entire timestamp",
			limit: 2,
			lines: []string{older + "a", older + "b", newest + "c"},
		},
		{
			name:   "single timestamp exceeds byte budget",
			limit:  3,
			lines:  []string{older + "a", newest + strings.Repeat("b", 9000), newest + strings.Repeat("c", 9000)},
			reason: "partial_timestamp",
		},
		{
			name:   "single timestamp exceeds line limit",
			limit:  1,
			lines:  []string{newest + "b", newest + "c"},
			reason: "partial_timestamp",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			params := getServiceLogsParams{Limit: tc.limit}
			response, err := serviceLogsResponse(swarm.ServiceLogsResult{Lines: tc.lines}, params, true, false)
			require.NoError(t, err)
			data, err := json.Marshal(response.Payload)
			require.NoError(t, err)
			var page struct {
				Logs      []string `json:"logs"`
				NextUntil string   `json:"next_until"`
				Truncated bool     `json:"truncated"`
				Reason    string   `json:"truncation_reason"`
			}
			require.NoError(t, json.Unmarshal(data, &page))
			assert.Equal(t, tc.lines[len(tc.lines)-1:], page.Logs)
			assert.Equal(t, strings.TrimSpace(newest), page.NextUntil)
			assert.Equal(t, tc.reason != "", page.Truncated)
			assert.Equal(t, tc.reason, page.Reason)
		})
	}
}
