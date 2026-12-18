package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	domain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain/journalmock"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/mock/gomock"
)

func TestDockerEventListFiltersAndPagination(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	from := "2026-12-10T09:51:00+03:00"
	to := "2026-12-10T06:57:01Z"
	parsedTo, err := time.Parse(time.RFC3339, to)
	require.NoError(t, err)
	explicit := dockerEventListRequest{
		From: &from, To: &to, NodeIDs: []string{"node"}, StackNames: []string{"prod"}, ServiceNames: []string{"prod_api"},
		TaskIDs: []string{"task"}, ObjectTypes: []string{"container", "network"}, MinimumSeverity: new(domain.JournalSeverityError),
		Limit: new(100), Cursor: "opaque:cursor",
	}
	parsedFrom, err := time.Parse(time.RFC3339, from)
	require.NoError(t, err)
	for _, tc := range []struct {
		name  string
		req   dockerEventListRequest
		query domain.JournalQuery
	}{
		{"defaults", dockerEventListRequest{}, domain.JournalQuery{From: now.Add(-24 * time.Hour), Limit: 20}},
		{"relative hour", dockerEventListRequest{Window: "1h"}, domain.JournalQuery{From: now.Add(-time.Hour), Limit: 20}},
		{"historical", dockerEventListRequest{From: &from, To: &to}, domain.JournalQuery{From: parsedFrom, To: &parsedTo, Limit: 20}},
		{"explicit", explicit, domain.JournalQuery{From: parsedFrom, To: &parsedTo, NodeIDs: explicit.NodeIDs, StackNames: explicit.StackNames,
			ServiceNames: explicit.ServiceNames, TaskIDs: explicit.TaskIDs, ObjectTypes: explicit.ObjectTypes,
			MinimumSeverity: domain.JournalSeverityError, Limit: 100, Cursor: explicit.Cursor}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := journalmock.NewMockJournalReader(gomock.NewController(t))
			reader.EXPECT().SearchEvents(gomock.Any(), tc.query).Return(domain.JournalEventPage{
				Events: []domain.JournalEvent{{ID: "event-id", OccurredAt: now, NodeID: "node", Action: "die",
					ExitCode: new(int32(137)), Attributes: map[string]string{"private": "attribute-canary"}}}, NextCursor: "next"}, nil)
			if tc.query.Cursor == "" && tc.query.MinimumSeverity == "" {
				errorQuery := tc.query
				errorQuery.MinimumSeverity = domain.JournalSeverityError
				errorQuery.Limit = 5
				reader.EXPECT().SearchEvents(gomock.Any(), errorQuery).Return(domain.JournalEventPage{
					Events: []domain.JournalEvent{{ID: "older-error", ExitCode: new(int32(42))}}, NextCursor: "more-errors",
				}, nil)
			}
			result, err := NewDockerEventList(reader, func() time.Time { return now }).Execute(t.Context(), routing.Request{Payload: tc.req})
			require.NoError(t, err)
			response := result.Payload.(dockerEventListResponse)
			assert.Equal(t, tc.query.From, response.From)
			assert.Equal(t, tc.query.To, response.To)
			assert.Equal(t, "next", response.NextCursor)
			assert.True(t, response.HasMore)
			assert.Contains(t, response.PaginationNote, "Partial page only")
			if tc.query.Cursor == "" {
				require.True(t, response.ErrorSampleChecked)
				require.Equal(t, "older-error", response.ErrorSample[0].ID)
				require.Equal(t, "more-errors", response.ErrorSampleNextCursor)
			}

			require.Len(t, response.Events, 1)
			assert.Equal(t, int32(137), *response.Events[0].ExitCode)
			raw, err := json.Marshal(response)
			require.NoError(t, err)
			assert.NotContains(t, string(raw), "attribute")
			assert.Contains(t, string(raw), `"exit_code":137`)
			assert.Contains(t, string(raw), `"next_cursor":"next"`)
			assert.Contains(t, string(raw), `"has_more":true`)
			assert.Contains(t, string(raw), `"pagination_note"`)
		})
	}

	t.Run("omits pagination_note when no further pages remain", func(t *testing.T) {
		reader := journalmock.NewMockJournalReader(gomock.NewController(t))
		reader.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(domain.JournalEventPage{
			Events: []domain.JournalEvent{{ID: "only-event", OccurredAt: now, Action: "die"}},
		}, nil)
		result, execErr := NewDockerEventList(reader, func() time.Time { return now }).Execute(t.Context(), routing.Request{
			Payload: dockerEventListRequest{MinimumSeverity: new(domain.JournalSeverityError)},
		})
		require.NoError(t, execErr)
		response := result.Payload.(dockerEventListResponse)
		assert.False(t, response.HasMore)
		assert.Empty(t, response.PaginationNote)
		raw, marshalErr := json.Marshal(response)
		require.NoError(t, marshalErr)
		assert.NotContains(t, string(raw), `"pagination_note"`)
	})
}

func TestDockerEventValidation(t *testing.T) {
	reader := journalmock.NewMockJournalReader(gomock.NewController(t))
	list := NewDockerEventList(reader, time.Now)
	for _, tc := range []struct {
		req  dockerEventListRequest
		want string
	}{
		{dockerEventListRequest{Limit: new(0)}, "limit"},
		{dockerEventListRequest{Window: "-1h"}, "window"},
		{dockerEventListRequest{Window: "721h"}, "window"},
		{dockerEventListRequest{Window: "1h", From: new("2026-01-01T00:00:00Z")}, "not both"},
		{dockerEventListRequest{Window: "1h", To: new("2026-01-01T00:00:00Z")}, "not both"},
		{dockerEventListRequest{To: new("2026-01-01T00:00:00Z")}, "requires from"},
		{dockerEventListRequest{From: new("2026-01-01T00:00:00Z"), To: new("today")}, "to must"},
		{dockerEventListRequest{From: new("2026-01-01T00:00:00Z"), To: new("2025-12-31T23:59:59Z")}, "to must"},
		{dockerEventListRequest{Limit: new(-1)}, "limit"},
		{dockerEventListRequest{Limit: new(101)}, "limit"},
		{dockerEventListRequest{From: new("yesterday")}, "from"},
		{dockerEventListRequest{From: new("")}, "from"},
		{dockerEventListRequest{MinimumSeverity: new(domain.JournalSeverity("fatal"))}, "minimum_severity"},
		{dockerEventListRequest{MinimumSeverity: new(domain.JournalSeverity(""))}, "minimum_severity"},
	} {
		_, err := list.Execute(t.Context(), routing.Request{Payload: tc.req})
		assert.ErrorContains(t, err, tc.want)
	}
	for _, id := range []string{"", " \t "} {
		_, err := NewDockerEventGet(reader).Execute(t.Context(), routing.Request{Payload: dockerEventGetRequest{ID: id}})
		assert.ErrorContains(t, err, "id must not be empty")
	}
}

func TestDockerEventToolsShowLocalObservations(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	events := []domain.JournalEvent{
		{ID: "reboot", NodeID: "worker", OccurredAt: now.Add(-time.Minute), Severity: domain.JournalSeverityInfo, Source: "procfs",
			Scope: "local", ObjectType: "node", Action: "rebooted", ActorID: "worker", SeverityReason: "node_rebooted"},
		{ID: "restart", NodeID: "worker", OccurredAt: now.Add(-time.Second), Severity: domain.JournalSeverityInfo, Source: "procfs",
			Scope: "local", ObjectType: "daemon", Action: "restarted", ActorID: "engine", SeverityReason: "daemon_restarted"},
		{ID: "reload", NodeID: "worker", OccurredAt: now, Severity: domain.JournalSeverityInfo, Source: "docker_events",
			Scope: "local", ObjectType: "daemon", Action: "reload", ActorID: "engine", SeverityReason: "daemon_reloaded"},
	}
	reader := journalmock.NewMockJournalReader(gomock.NewController(t))
	req := dockerEventListRequest{NodeIDs: []string{"worker"}, ObjectTypes: []string{"node", "daemon"},
		MinimumSeverity: new(domain.JournalSeverityInfo)}
	reader.EXPECT().SearchEvents(gomock.Any(), domain.JournalQuery{
		From: now.Add(-24 * time.Hour), NodeIDs: req.NodeIDs, ObjectTypes: req.ObjectTypes,
		MinimumSeverity: domain.JournalSeverityInfo, Limit: 20,
	}).Return(domain.JournalEventPage{Events: events}, nil)
	reader.EXPECT().SearchEvents(gomock.Any(), domain.JournalQuery{
		From: now.Add(-24 * time.Hour), NodeIDs: req.NodeIDs, ObjectTypes: req.ObjectTypes,
		MinimumSeverity: domain.JournalSeverityError, Limit: 5,
	}).Return(domain.JournalEventPage{}, nil)

	list := NewDockerEventList(reader, func() time.Time { return now })
	get := NewDockerEventGet(reader)
	result, err := list.Execute(t.Context(), routing.Request{Payload: req})
	require.NoError(t, err)
	summaries := result.Payload.(dockerEventListResponse).Events
	require.Len(t, summaries, len(events))
	for i, event := range events {
		assert.Equal(t, event.ID, summaries[i].ID)
		assert.Equal(t, event.OccurredAt, summaries[i].OccurredAt)
		assert.Equal(t, event.SeverityReason, summaries[i].SeverityReason)
		assert.Equal(t, event.Action, summaries[i].Action)
		reader.EXPECT().GetEvent(gomock.Any(), event.ID).Return(event, nil)
		result, err := get.Execute(t.Context(), routing.Request{Payload: dockerEventGetRequest{ID: event.ID}})
		require.NoError(t, err)
		detail := result.Payload.(dockerEventGetResponse).Event
		assert.Equal(t, summaries[i], detail.dockerEventSummary)
		assert.Equal(t, event.Source, detail.Source)
		assert.Empty(t, detail.Attributes)
	}
	for _, description := range []string{list.Definition().Description, get.Definition().Description} {
		assert.Contains(t, description, "OS boot time (node/rebooted)")
		assert.Contains(t, description, "dockerd process start time (daemon/restarted)")
		assert.Contains(t, description, "detection time as a fallback")
	}
}

func TestDockerEventGetFullDetailsAndBounds(t *testing.T) {
	for _, large := range []bool{false, true} {
		t.Run(fmt.Sprint(large), func(t *testing.T) {
			reader := journalmock.NewMockJournalReader(gomock.NewController(t))
			values := map[string]string{"a": "docker metadata"}
			if large {
				values["a"] = strings.Repeat("界", maxDockerEventAttributeValueChars+1)
				for i := 0; i < maxDockerEventAttributes+1; i++ {
					values[fmt.Sprintf("key-%02d", i)] = "value"
				}
				values[strings.Repeat("b", maxDockerEventAttributeKeyChars+1)] = "overlong key"
			}
			event := domain.JournalEvent{ID: "event", ProducerID: "producer", Sequence: 42, ReceivedAt: time.Now(),
				Source: "docker", Classifier: "v1", Action: "oom", Attributes: values}
			reader.EXPECT().GetEvent(gomock.Any(), "event").Return(event, nil)
			result, err := NewDockerEventGet(reader).Execute(t.Context(), routing.Request{Payload: dockerEventGetRequest{ID: "event"}})
			require.NoError(t, err)
			detail := result.Payload.(dockerEventGetResponse).Event
			assert.Equal(t, event.ProducerID, detail.ProducerID)
			assert.Equal(t, event.Sequence, detail.Sequence)
			assert.Equal(t, event.ReceivedAt, detail.ReceivedAt)
			assert.Equal(t, event.Source, detail.Source)
			assert.Equal(t, event.Classifier, detail.Classifier)
			assert.Equal(t, large, detail.AttributesTruncated)
			if large {
				assert.Len(t, detail.Attributes, maxDockerEventAttributes)
				assert.Equal(t, maxDockerEventAttributeValueChars, utf8.RuneCountInString(detail.Attributes["a"]))
				assert.Equal(t, maxDockerEventAttributeValueChars+1, utf8.RuneCountInString(values["a"]))
			} else {
				assert.Equal(t, values, detail.Attributes)
			}
			encoded, err := json.Marshal(result.Payload)
			require.NoError(t, err)
			assert.Contains(t, string(encoded), `"id":"event"`)
			assert.Contains(t, string(encoded), `"attributes":`)
		})
	}
}

func TestDockerEventErrorsAreSafe(t *testing.T) {
	for _, tc := range []struct{ failure, want error }{
		{domain.ErrJournalEventNotFound, domain.ErrJournalEventNotFound},
		{domain.ErrJournalQueryInvalid, domain.ErrJournalQueryInvalid},
		{domain.ErrJournalUnavailable, domain.ErrJournalUnavailable},
		{context.Canceled, context.Canceled},
		{context.DeadlineExceeded, domain.ErrJournalUnavailable},
		{errors.New("transport failure"), domain.ErrJournalUnavailable},
	} {
		t.Run(tc.failure.Error(), func(t *testing.T) {
			reader := journalmock.NewMockJournalReader(gomock.NewController(t))
			failure := fmt.Errorf("%w: private transport canary", tc.failure)
			reader.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(domain.JournalEventPage{}, failure)
			reader.EXPECT().GetEvent(gomock.Any(), "event").Return(domain.JournalEvent{}, failure)
			_, err := NewDockerEventList(reader, time.Now).Execute(t.Context(), routing.Request{Payload: dockerEventListRequest{}})
			assert.ErrorIs(t, err, tc.want)
			assert.ErrorContains(t, err, tc.want.Error())
			_, err = NewDockerEventGet(reader).Execute(t.Context(), routing.Request{Payload: dockerEventGetRequest{ID: "event"}})
			assert.ErrorIs(t, err, tc.want)
			assert.ErrorContains(t, err, tc.want.Error())
		})
	}
}

func TestDockerEventToolDefinitions(t *testing.T) {
	reader := journalmock.NewMockJournalReader(gomock.NewController(t))
	for _, tool := range []routing.Tool{NewDockerEventList(reader, time.Now), NewDockerEventGet(reader)} {
		def := tool.Definition()
		assert.False(t, def.Writable)
		assert.True(t, def.IncidentInvestigation)
		assert.False(t, toolResultCanBeTraced(string(def.Name)))
		assert.Equal(t, false, def.ParametersJSONSchema["additionalProperties"])
		assert.Contains(t, def.Description, "untrusted")
	}
}

func TestDockerEventExecutorTracesOnlyResultSize(t *testing.T) {
	reader := journalmock.NewMockJournalReader(gomock.NewController(t))
	sample := domain.JournalEvent{ID: "event", ActorName: "actor-canary", Attributes: map[string]string{"secret": "attribute-canary"}}
	reader.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(domain.JournalEventPage{Events: []domain.JournalEvent{sample}}, nil).Times(2)
	reader.EXPECT().GetEvent(gomock.Any(), "event").Return(sample, nil)
	executor := NewExecutor(Dependencies{Metrics: metrics.NopMCP{}, Journal: reader})
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()), sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	executor.tracer = provider.Tracer("test")
	for _, tc := range []struct{ name, args string }{{"docker_event_list", `{}`}, {"docker_event_get", `{"id":"event"}`}} {
		result, err := executor.Execute(t.Context(), routing.Request{ToolName: tc.name, Payload: tc.args})
		require.NoError(t, err)
		assert.Contains(t, result, "actor-canary")
		spans := recorder.Ended()
		attributes := spans[len(spans)-1].Attributes()
		assert.Contains(t, attributes, tracing.AssistantToolResultChars.Int(utf8.RuneCountInString(result)))
		assert.NotContains(t, fmt.Sprint(attributes), "actor-canary")
		assert.NotContains(t, fmt.Sprint(attributes), "attribute-canary")
		for _, attr := range attributes {
			assert.NotEqual(t, tracing.GenAIToolCallResult, attr.Key)
		}
	}
}

func TestDockerEventQualifiedServiceIdentity(t *testing.T) {
	names := []string{"prod/api", "other_api", "standalone"}
	query, err := (dockerEventListRequest{ServiceNames: names}).query(time.Now)
	require.NoError(t, err)
	require.Equal(t, []string{"prod_api", "other_api", "standalone"}, query.ServiceNames)
	require.Equal(t, "prod/api", names[0], "do not mutate request or broaden its scope")
}

func TestDockerEventListShortServiceNameResolutionAndAmbiguity(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	catalog := []servicedomain.Info{
		{Stack: "testenv-other", Name: "whoami", FullName: "testenv-other_whoami"},
		{Stack: "testenv-whoami", Name: "whoami", FullName: "testenv-whoami_whoami"},
		{Stack: "testenv-valkey", Name: "valkey", FullName: "testenv-valkey_valkey"},
	}

	t.Run("rejects ambiguous short name without calling journal", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		reader := journalmock.NewMockJournalReader(ctrl)
		services := NewMockServicesReader(ctrl)
		services.EXPECT().ReadAll(gomock.Any()).Return(catalog, nil)

		tool := NewDockerEventList(reader, func() time.Time { return now }, services)
		_, err := tool.Execute(t.Context(), routing.Request{
			Payload: dockerEventListRequest{ServiceNames: []string{"whoami"}},
		})
		require.Error(t, err)
		assert.ErrorContains(t, err, "ambiguous short service name")
		assert.ErrorContains(t, err, "testenv-other/whoami")
		assert.ErrorContains(t, err, "testenv-whoami/whoami")
	})

	t.Run("normalizes unique short name to full swarm name", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		reader := journalmock.NewMockJournalReader(ctrl)
		services := NewMockServicesReader(ctrl)
		services.EXPECT().ReadAll(gomock.Any()).Return(catalog, nil)
		expectedQuery := domain.JournalQuery{
			From:         now.Add(-time.Hour),
			ServiceNames: []string{"testenv-valkey_valkey"},
			Limit:        defaultDockerEventLimit,
		}
		reader.EXPECT().SearchEvents(gomock.Any(), expectedQuery).Return(domain.JournalEventPage{}, nil)
		errorQuery := expectedQuery
		errorQuery.MinimumSeverity = domain.JournalSeverityError
		errorQuery.Limit = 5
		reader.EXPECT().SearchEvents(gomock.Any(), errorQuery).Return(domain.JournalEventPage{}, nil)

		tool := NewDockerEventList(reader, func() time.Time { return now }, services)
		_, err := tool.Execute(t.Context(), routing.Request{
			Payload: dockerEventListRequest{Window: "1h", ServiceNames: []string{"valkey"}},
		})
		require.NoError(t, err)
	})

	t.Run("qualifies bare short name with single explicit stack", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		reader := journalmock.NewMockJournalReader(ctrl)
		services := NewMockServicesReader(ctrl)
		expectedQuery := domain.JournalQuery{
			From:         now.Add(-time.Hour),
			StackNames:   []string{"testenv-whoami"},
			ServiceNames: []string{"testenv-whoami_whoami"},
			Limit:        defaultDockerEventLimit,
		}
		reader.EXPECT().SearchEvents(gomock.Any(), expectedQuery).Return(domain.JournalEventPage{}, nil)
		errorQuery := expectedQuery
		errorQuery.MinimumSeverity = domain.JournalSeverityError
		errorQuery.Limit = 5
		reader.EXPECT().SearchEvents(gomock.Any(), errorQuery).Return(domain.JournalEventPage{}, nil)

		tool := NewDockerEventList(reader, func() time.Time { return now }, services)
		_, err := tool.Execute(t.Context(), routing.Request{
			Payload: dockerEventListRequest{
				Window:       "1h",
				StackNames:   []string{"testenv-whoami"},
				ServiceNames: []string{"whoami"},
			},
		})
		require.NoError(t, err)
	})

	t.Run("suggests catalog full_name when mistyped service returns zero events", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		reader := journalmock.NewMockJournalReader(ctrl)
		services := NewMockServicesReader(ctrl)
		services.EXPECT().ReadAll(gomock.Any()).Return(catalog, nil)
		reader.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(domain.JournalEventPage{}, nil).Times(2)

		tool := NewDockerEventList(reader, func() time.Time { return now }, services)
		_, err := tool.Execute(t.Context(), routing.Request{
			Payload: dockerEventListRequest{Window: "24h", ServiceNames: []string{"testenv_whoami"}},
		})
		require.Error(t, err)
		assert.ErrorContains(t, err, `no events matched "testenv_whoami"`)
		assert.ErrorContains(t, err, "testenv-whoami_whoami")
		assert.ErrorContains(t, err, "testenv-other_whoami")
	})

	t.Run("returns retained events for uncataloged service when events exist", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		reader := journalmock.NewMockJournalReader(ctrl)
		services := NewMockServicesReader(ctrl)
		services.EXPECT().ReadAll(gomock.Any()).Return(catalog, nil)
		reader.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(domain.JournalEventPage{
			Events: []domain.JournalEvent{{ID: "ev-1", ServiceName: "testenv_whoami", Action: "die"}},
		}, nil)
		reader.EXPECT().SearchEvents(gomock.Any(), gomock.Any()).Return(domain.JournalEventPage{}, nil)

		tool := NewDockerEventList(reader, func() time.Time { return now }, services)
		res, err := tool.Execute(t.Context(), routing.Request{
			Payload: dockerEventListRequest{Window: "24h", ServiceNames: []string{"testenv_whoami"}},
		})
		require.NoError(t, err)
		payload := res.Payload.(dockerEventListResponse)
		require.Len(t, payload.Events, 1)
	})
}
