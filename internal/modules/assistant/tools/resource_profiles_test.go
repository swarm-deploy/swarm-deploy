package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/mock/gomock"
)

func TestResourceProfileExecutorTracesOnlyResultSize(t *testing.T) {
	reader := NewMockResourceProfileQuery(gomock.NewController(t))
	reader.EXPECT().GetServiceResourceProfile(gomock.Any(), "prod_api", 24*time.Hour).Return(
		usecase.EnrichedResourceProfile{ServiceName: "profile-result-canary"}, nil)
	reader.EXPECT().GetContainerTimeline(gomock.Any(), "task-1", "", 24*time.Hour).Return(
		domain.ContainerTimeline{Container: domain.ContainerMetadata{WorkloadName: "timeline-result-canary"}}, nil)
	reader.EXPECT().GetNodeTopConsumers(gomock.Any(), "node-1", time.Hour, 10, domain.ConsumerSortMemory).Return(
		domain.NodeTopConsumers{Containers: []domain.TopConsumer{
			{Container: domain.ContainerMetadata{WorkloadName: "consumer-result-canary"}},
		}}, nil)

	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()), sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	executor := resourceToolExecutor(reader, config.Spec{})
	executor.tracer = provider.Tracer("test")
	for _, tc := range []struct{ name, args, canary string }{
		{"get_service_resource_profile", `{"service_name":"prod_api"}`, "profile-result-canary"},
		{"get_container_timeline", `{"task_id":"task-1"}`, "timeline-result-canary"},
		{"get_node_top_consumers", `{"node_id":"node-1"}`, "consumer-result-canary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := executor.Execute(t.Context(), routing.Request{ToolName: tc.name, Payload: tc.args})
			require.NoError(t, err)
			assert.Contains(t, result, tc.canary)
			spans := recorder.Ended()
			require.NotEmpty(t, spans)
			attributes := spans[len(spans)-1].Attributes()
			assert.Contains(t, attributes, tracing.AssistantToolResultChars.Int(utf8.RuneCountInString(result)))
			assert.NotContains(t, fmt.Sprint(attributes), tc.canary)
			for _, attr := range attributes {
				assert.NotEqual(t, tracing.GenAIToolCallResult, attr.Key)
			}
		})
	}
}

func resourceToolExecutor(reader ResourceProfileQuery, spec config.Spec) *Executor {
	return NewExecutor(&resources.Module{}, nil, &gitops.Module{}, nil, nil, nil, &alertmanagement.Module{},
		&event.Module{}, &swarm.Swarm{}, nil, nil, nil, nil, nil,
		metrics.NewGroup(metrics.CreateGroupParams{}).MCP, spec, nil, reader)
}

func TestResourceProfileToolsRegistrationAndAllowlist(t *testing.T) {
	names := []string{"get_service_resource_profile", "get_container_timeline", "get_node_top_consumers"}
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[enabled], func(t *testing.T) {
			var reader ResourceProfileQuery
			if enabled {
				reader = NewMockResourceProfileQuery(gomock.NewController(t))
			}
			spec := config.Spec{}
			spec.Assistant.Tools = append([]string{configGetToolName}, names...)
			executor := resourceToolExecutor(reader, spec)
			response, err := executor.Execute(t.Context(), routing.Request{ToolName: configGetToolName, Payload: `{"section":"assistant"}`})
			require.NoError(t, err)
			for _, name := range names {
				assert.Equal(t, enabled, slices.ContainsFunc(executor.Definitions(), func(def routing.ToolDefinition) bool {
					return string(def.Name) == name && !def.Writable && def.IncidentInvestigation
				}))
				if enabled {
					assert.Contains(t, response, name)
				} else {
					assert.NotContains(t, response, name)
					_, err := executor.Execute(t.Context(), routing.Request{ToolName: name, Payload: "{}"})
					assert.ErrorContains(t, err, "unknown tool")
				}
			}
		})
	}
}
func TestResourceProfileToolsSerialize(t *testing.T) {
	reader := NewMockResourceProfileQuery(gomock.NewController(t))
	executor := resourceToolExecutor(reader, config.Spec{})
	reader.EXPECT().GetServiceResourceProfile(gomock.Any(), "prod_api", 24*time.Hour).Return(usecase.EnrichedResourceProfile{
		ServiceName: "prod_api", Configured: usecase.ConfiguredResources{CPULimit: 1, MemLimitMB: 512, Replicas: 2},
		ServiceResourceProfile: domain.ServiceResourceProfile{
			Usage:   domain.ResourceUsage{CPUP95: 0.8, MemP95MB: 456, CPUThrottledRatio: 0.2},
			Signals: domain.ResourceSignals{MemTrend: "MONOTONIC_GROWTH", OOMKillsTotal: 2, LeakingContainers: []domain.LeakingContainer{{TaskID: "task-1", NodeID: "node-1", SlopeMBPerHour: 12}}},
		}, PlacementHeadroom: usecase.PlacementHeadroom{EligibleNodesCount: 1, MinFreeMemMB: 128},
	}, nil)
	result, err := executor.Execute(t.Context(), routing.Request{ToolName: "get_service_resource_profile", Payload: `{"service_name":"prod_api"}`})
	require.NoError(t, err)
	for _, want := range []string{`"configured":`, `"cpu_limit":1`, `"cpu_p95":0.8`, `"mem_p95_mb":456`, `"cpu_throttled_ratio":0.2`, `"mem_trend":"MONOTONIC_GROWTH"`, `"task_id":"task-1"`, `"node_id":"node-1"`, `"slope_mb_per_hour":12`, `"min_free_mem_mb":128`, `"leak_guidance":`} {
		assert.Contains(t, result, want)
	}

	def := (&serviceResourceProfileTool{reader: reader}).Definition()
	assert.NotContains(t, def.Description, "leak")

	for _, trend := range []string{"INSUFFICIENT_DATA", "STABLE"} {
		reader.EXPECT().GetServiceResourceProfile(gomock.Any(), "valkey", time.Hour).Return(usecase.EnrichedResourceProfile{
			ServiceName: "valkey",
			ServiceResourceProfile: domain.ServiceResourceProfile{
				Signals: domain.ResourceSignals{MemTrend: trend, LeakingContainers: []domain.LeakingContainer{}},
			},
		}, nil)
		nonLeakingResult, execErr := executor.Execute(t.Context(), routing.Request{
			ToolName: "get_service_resource_profile", Payload: `{"service_name":"valkey","window":"1h"}`,
		})
		require.NoError(t, execErr)
		assert.NotContains(t, nonLeakingResult, "leak")
	}
	timestamp := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	points := make([]domain.TimelinePoint, 289)
	for i := range points {
		points[i] = domain.TimelinePoint{BucketTS: timestamp.Add(time.Duration(i) * 5 * time.Minute), CPUAvg: 0.4, CPUMax: 0.7, MemAvgMB: 200, MemMaxMB: 300}
	}
	points[143].OOMKills = 2
	points[143].CPUThrottledRatio = 0.9
	points[143].MemMaxMB = 640
	reader.EXPECT().GetContainerTimeline(gomock.Any(), "task-1", "", 24*time.Hour).Return(domain.ContainerTimeline{Container: domain.ContainerMetadata{TaskID: "task-1", Kind: "swarm_task"}, Points: points}, nil)
	raw, err := executor.Execute(t.Context(), routing.Request{ToolName: "get_container_timeline", Payload: `{"task_id":"task-1"}`})
	require.NoError(t, err)
	var compressed compactContainerTimeline
	require.NoError(t, json.Unmarshal([]byte(raw), &compressed))
	assert.Equal(t, len(points), compressed.OriginalPoints)
	require.Len(t, compressed.Points, 48)
	var oom int64
	var peak, throttle float64
	for _, p := range compressed.Points {
		oom += p.OOMKills
		peak = max(peak, p.MemMaxMB)
		throttle = max(throttle, p.CPUThrottledRatio)
	}
	assert.Equal(t, int64(2), oom)
	assert.Equal(t, 640.0, peak)
	assert.Equal(t, 0.9, throttle)
	assert.Equal(t, timestamp, compressed.Points[0].BucketTS)
	reader.EXPECT().GetContainerTimeline(gomock.Any(), "", "c-2", 7*24*time.Hour).Return(domain.ContainerTimeline{Points: points[:2]}, nil)
	raw, err = executor.Execute(t.Context(), routing.Request{ToolName: "get_container_timeline", Payload: `{"container_id":"c-2","window":"7d"}`})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(raw), &compressed))
	assert.Equal(t, points[:2], compressed.Points)
	reader.EXPECT().GetNodeTopConsumers(gomock.Any(), "node-1", time.Hour, 10, domain.ConsumerSortCPU).Return(domain.NodeTopConsumers{Containers: []domain.TopConsumer{
		{Container: domain.ContainerMetadata{Kind: "compose", WorkloadName: "metrics"}, CPUMax: 1.2, MemMaxMB: 900, OOMKills: 1},
		{Container: domain.ContainerMetadata{Kind: "standalone", WorkloadName: "debug"}, CPUMax: 0.9},
	}}, nil)
	raw, err = executor.Execute(t.Context(), routing.Request{ToolName: "get_node_top_consumers", Payload: `{"node_id":"node-1","sort_by":"cpu_max"}`})
	require.NoError(t, err)
	for _, want := range []string{`"kind":"compose"`, `"kind":"standalone"`, `"mem_max_mb":900`, `"cpu_max":1.2`, `"oom_kills":1`} {
		assert.Contains(t, raw, want)
	}
}

func TestResourceProfileToolsValidateArguments(t *testing.T) {
	executor := resourceToolExecutor(NewMockResourceProfileQuery(gomock.NewController(t)), config.Spec{})
	for _, tc := range []struct{ name, args, message string }{
		{"get_service_resource_profile", `{}`, "service_name"},
		{"get_service_resource_profile", `{"service_name":"api","window":"2h"}`, "window"},
		{"get_container_timeline", `{}`, "exactly one"},
		{"get_container_timeline", `{"task_id":"t","container_id":"c"}`, "exactly one"},
		{"get_node_top_consumers", `{"node_id":"n","sort_by":"bad"}`, "sort_by"},
		{"get_node_top_consumers", `{}`, "node_id"},
	} {
		t.Run(tc.name+tc.args, func(t *testing.T) {
			_, err := executor.Execute(t.Context(), routing.Request{ToolName: tc.name, Payload: tc.args})
			assert.ErrorContains(t, err, tc.message)
		})
	}
}
