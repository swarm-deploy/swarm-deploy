package tools

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/deploymenttimeline"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/mock/gomock"
)

func TestDeploymentTimelineToolDefinition(t *testing.T) {
	tool := NewDeploymentTimelineGet(NewMockDeploymentTimelineBuilder(gomock.NewController(t)))
	definition := tool.Definition()
	assert.Equal(t, config.AssistantToolNameDeployTimelineGet, definition.Name)
	assert.False(t, definition.Writable)
	assert.True(t, definition.IncidentInvestigation)
	assert.Contains(t, definition.Description, "untrusted")
	assert.Contains(t, definition.Description, "completeness")
	assert.Equal(t, []string{"deployment_id"}, definition.ParametersJSONSchema["required"])
	assert.Equal(t, false, definition.ParametersJSONSchema["additionalProperties"])
	properties := definition.ParametersJSONSchema["properties"].(map[string]any)
	require.Len(t, properties, 1)
	assert.Equal(t, "string", properties["deployment_id"].(map[string]any)["type"])
}

func TestDeploymentTimelineExecutorRegistrationSerializationAndTracing(t *testing.T) {
	builder := NewMockDeploymentTimelineBuilder(gomock.NewController(t))
	expected := deploymenttimeline.DeploymentTimeline{
		Deployment: deploymenttimeline.DeploymentSummary{ID: "deployment"},
		Events: []deploymenttimeline.TimelineEvent{
			{ID: "commit", Kind: deploymenttimeline.CommitCreated, OccurredAt: time.Unix(1, 0).UTC(), Actor: &deploymenttimeline.Actor{Name: "untrusted-author-canary"}},
			{ID: "start", Kind: deploymenttimeline.AttemptStarted, OccurredAt: time.Unix(2, 0).UTC()},
		},
		Completeness: deploymenttimeline.Completeness{CommitResolved: true, JournalAvailable: false, JournalTruncated: true, Truncated: true},
	}
	builder.EXPECT().Build(gomock.Any(), "deployment").Return(expected, nil).Times(1)
	executor := NewExecutor(&resources.Module{}, nil, &gitops.Module{}, nil, nil, nil, &alertmanagement.Module{},
		&event.Module{}, &swarm.Swarm{}, nil, nil, nil, nil, nil,
		metrics.NewGroup(metrics.CreateGroupParams{}).MCP, config.Spec{}, nil, nil, nil)
	executor.RegisterDeploymentTimelineTool(builder)
	var registered int
	for _, definition := range executor.Definitions() {
		if definition.Name == config.AssistantToolNameDeployTimelineGet {
			registered++
		}
	}
	assert.Equal(t, 1, registered)
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()), sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	executor.tracer = provider.Tracer("test")
	encoded, err := executor.Execute(t.Context(), routing.Request{ToolName: "deploy_timeline_get", Payload: `{"deployment_id":" deployment "}`})
	require.NoError(t, err)
	var result deploymentTimelineToolResponse
	require.NoError(t, json.Unmarshal([]byte(encoded), &result))
	assert.Equal(t, expected, result.DeploymentTimeline)
	assert.Equal(t, 0, result.CorrelatedJournalEvents)
	assert.Equal(t, 0, result.CorrelatedContainerEvents)

	journalCount, containerCount := CountTimelineRuntimeEvents([]deploymenttimeline.TimelineEvent{
		{ID: "commit:abc", Kind: deploymenttimeline.CommitCreated},
		{ID: "journal:1", Kind: deploymenttimeline.TaskStarted, Runtime: &deploymenttimeline.RuntimeRef{ObjectType: "task"}},
		{ID: "journal:2", Kind: deploymenttimeline.ContainerStarted, Runtime: &deploymenttimeline.RuntimeRef{ObjectType: "container"}},
		{ID: "journal:3", Kind: deploymenttimeline.RuntimeError, Runtime: &deploymenttimeline.RuntimeRef{ObjectType: "container"}},
	})
	assert.Equal(t, 3, journalCount)
	assert.Equal(t, 2, containerCount)
	spans := recorder.Ended()
	require.Len(t, spans, 1)
	attributes := spans[0].Attributes()
	assert.Contains(t, attributes, tracing.AssistantToolResultChars.Int(utf8.RuneCountInString(encoded)))
	assert.NotContains(t, fmt.Sprint(attributes), "untrusted-author-canary")
	for _, attribute := range attributes {
		assert.NotEqual(t, tracing.GenAIToolCallResult, attribute.Key)
	}
}

func TestDeploymentTimelineToolValidationAndError(t *testing.T) {
	for _, payload := range []any{deploymentTimelineRequest{}, deploymentTimelineRequest{DeploymentID: " \t "}, 1} {
		builder := NewMockDeploymentTimelineBuilder(gomock.NewController(t))
		_, err := NewDeploymentTimelineGet(builder).Execute(t.Context(), routing.Request{Payload: payload})
		require.Error(t, err)
	}
	builder := NewMockDeploymentTimelineBuilder(gomock.NewController(t))
	sentinel := errors.New("not found")
	builder.EXPECT().Build(gomock.Any(), "absent").Return(deploymenttimeline.DeploymentTimeline{}, sentinel).Times(1)
	_, err := NewDeploymentTimelineGet(builder).Execute(t.Context(), routing.Request{Payload: deploymentTimelineRequest{DeploymentID: "absent"}})
	require.ErrorIs(t, err, sentinel)
}
