package router

import (
	"bytes"
	"context"
	jsonv1 "encoding/json"
	jsonv2 "encoding/json/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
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
			completer := &recordingCompleter{response: llm.CompletionResponse{
				Content: `{"route":"platform","capabilities":[],"operation":null,"scoped_request":""}`,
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
			require.NotNil(t, completer.requests[0].StructuredOutput)
			assert.Equal(t, routeDecisionSchemaName, completer.requests[0].StructuredOutput.Name)
			assert.Equal(t, routeDecisionSchema(), completer.requests[0].StructuredOutput.Schema)
		})
	}
}

func TestRouterProvidesContextForEllipticalServiceFollowup(t *testing.T) {
	completer := &recordingCompleter{response: llm.CompletionResponse{
		Content: `{"route":"services","capabilities":["service_context","service_runtime"],"operation":null,"scoped_request":""}`,
	}}
	router := New(completer, "test-model", time.UTC)

	result, err := router.Route(t.Context(), Request{
		Message: "Секция volume заполнена?",
		RecentHistory: []conversation.Turn{
			{Role: "user", Content: "Проверь конфиги nginx-proxy"},
			{Role: "assistant", Content: "Конфигурация infra-nginx-proxy выглядит корректно."},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, RouteServices, result.Route)
	assert.Equal(t, []Capability{CapabilityServiceContext, CapabilityServiceRuntime}, result.Capabilities)

	require.Len(t, completer.requests, 1)
	messages := completer.requests[0].Messages
	require.Len(t, messages, 4)
	assert.Contains(t, messages[0].Content,
		"An elliptical follow-up remains part of the preceding supported task")
	assert.Contains(t, messages[0].Content,
		`Conversation: user "Проверь конфиги nginx-proxy"; assistant reports the service inspection; `+
			`user "Секция volume заполнена?" -> services; service_context + service_runtime`)
	assert.Equal(t, "Проверь конфиги nginx-proxy", messages[1].Content)
	assert.Equal(t, "Конфигурация infra-nginx-proxy выглядит корректно.", messages[2].Content)
	assert.Equal(t, "Секция volume заполнена?", messages[3].Content)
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
			content:         `{"route":"services","capabilities":[],"operation":{"type":"sync_pause_set","target":"prod/api","scope":"service","expires_at":"2026-11-30T15:00:00Z","replicas":null},"scoped_request":""}`,
			expectedType:    OperationSyncPauseSet,
			expectedInstant: timePointer(time.Date(2026, time.November, 30, 15, 0, 0, 0, time.UTC)),
			expectedOffset:  "2026-11-30T15:00:00Z",
		},
		{
			name:            "absolute offset",
			content:         `{"route":"services","capabilities":[],"operation":{"type":"sync_pause_set","target":"prod/api","scope":"service","expires_at":"2026-11-30T18:00:00+03:00","replicas":null},"scoped_request":""}`,
			expectedType:    OperationSyncPauseSet,
			expectedInstant: timePointer(time.Date(2026, time.November, 30, 15, 0, 0, 0, time.UTC)),
			expectedOffset:  "2026-11-30T18:00:00+03:00",
		},
		{
			name:         "no expiration",
			content:      `{"route":"services","capabilities":[],"operation":{"type":"sync_pause_set","target":"prod/api","scope":"service","expires_at":null,"replicas":null},"scoped_request":""}`,
			expectedType: OperationSyncPauseSet,
		},
		{
			name:         "other operation",
			content:      `{"route":"services","capabilities":[],"operation":{"type":"service_restart_trigger","target":"prod/api"},"scoped_request":""}`,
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

func TestRouteValidatesStructuredResponse(t *testing.T) {
	testCases := []struct {
		name           string
		response       llm.CompletionResponse
		expectedReason string
	}{
		{
			name: "markdown code fence",
			response: llm.CompletionResponse{Content: "```json\n" +
				`{"route":"platform","capabilities":[],"operation":null,"scoped_request":""}` + "\n```"},
			expectedReason: "invalid_response",
		},
		{name: "bare route", response: llm.CompletionResponse{Content: "platform"}, expectedReason: "invalid_response"},
		{name: "empty response", response: llm.CompletionResponse{}, expectedReason: "empty_response"},
		{name: "refusal", response: llm.CompletionResponse{Refusal: "private refusal"}, expectedReason: "refusal"},
		{
			name: "length",
			response: llm.CompletionResponse{
				Content:      `{"route":"platform","scoped_request":""}`,
				FinishReason: "length",
			},
			expectedReason: "incomplete_response",
		},
		{
			name: "unknown route",
			response: llm.CompletionResponse{
				Content: `{"route":"other","capabilities":[],"operation":null,"scoped_request":""}`,
			},
			expectedReason: "unknown_route",
		},
		{
			name: "unknown capability",
			response: llm.CompletionResponse{
				Content: `{"route":"platform","capabilities":["other"],"operation":null,"scoped_request":""}`,
			},
			expectedReason: "invalid_response",
		},
		{
			name: "operation forbidden for route",
			response: llm.CompletionResponse{
				Content: `{"route":"cluster","capabilities":[],"operation":{"type":"service_restart_trigger","target":"api"},"scoped_request":""}`,
			},
			expectedReason: "invalid_response",
		},
		{
			name: "service operation with unrelated scope",
			response: llm.CompletionResponse{
				Content: `{"route":"services","capabilities":["service_operations"],"operation":{"type":"service_self_heal_enable","target":"prometheus","replicas":null,"scope":"service","expires_at":null},"scoped_request":""}`,
			},
			expectedReason: "invalid_response",
		},
		{
			name: "deployment sync with target",
			response: llm.CompletionResponse{
				Content: `{"route":"deployments","capabilities":["deployment_sync"],"operation":{"type":"deploy_sync_trigger","target":"prometheus","replicas":null,"scope":"","expires_at":null},"scoped_request":""}`,
			},
			expectedReason: "invalid_response",
		},
		{
			name: "pause operation without scope",
			response: llm.CompletionResponse{
				Content: `{"route":"services","capabilities":["pause_sync"],"operation":{"type":"sync_pause_set","target":"prod/api","replicas":null,"scope":"","expires_at":null},"scoped_request":""}`,
			},
			expectedReason: "invalid_response",
		},
		{
			name: "negative replicas",
			response: llm.CompletionResponse{
				Content: `{"route":"services","capabilities":["service_operations"],"operation":{"type":"service_replicas_set","target":"prometheus","replicas":-1,"scope":"","expires_at":null},"scoped_request":""}`,
			},
			expectedReason: "invalid_response",
		},
		{
			name: "missing capabilities",
			response: llm.CompletionResponse{
				Content: `{"route":"platform","operation":null,"scoped_request":""}`,
			},
			expectedReason: "invalid_response",
		},
		{
			name: "missing scoped request",
			response: llm.CompletionResponse{
				Content: `{"route":"platform","capabilities":[],"operation":null}`,
			},
			expectedReason: "invalid_response",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			router := New(&recordingCompleter{response: testCase.response}, "test-model", time.UTC)
			_, err := router.Route(t.Context(), Request{Message: "test"})
			require.Error(t, err)
			assert.Equal(t, testCase.expectedReason, FallbackReason(err))
			assert.NotContains(t, err.Error(), "private")
		})
	}
}

func TestRouteNormalizesStructuredDecision(t *testing.T) {
	completer := &recordingCompleter{response: llm.CompletionResponse{
		Content:      `{"route":"services","capabilities":["service_context","service_context"],"operation":{"type":"sync_pause_set","target":"prod/api","replicas":2,"scope":"service","expires_at":null},"scoped_request":"Уменьши prod/api до двух реплик"}`,
		FinishReason: "stop",
	}}
	router := New(completer, "test-model", time.UTC)

	result, err := router.Route(t.Context(), Request{Message: "mixed request"})
	require.NoError(t, err)
	assert.Equal(t, RouteServices, result.Route)
	assert.Equal(t, []Capability{
		CapabilityServiceContext,
		CapabilityPauseSync,
		CapabilityServiceOperations,
	}, result.Capabilities)
	require.NotNil(t, result.Operation)
	assert.Equal(t, OperationSyncPauseSet, result.Operation.Type)
	assert.Equal(t, uint64(2), *result.Operation.Replicas)
	assert.Equal(t, "Уменьши prod/api до двух реплик", result.ScopedRequest)
}

func TestRouteDecisionSchemaContainsAllDomainConstants(t *testing.T) {
	schema := routeDecisionSchema()
	properties := requireSchemaProperties(t, schema["properties"])
	routeSchema := requireSchemaMap(t, requireSchemaProperty(t, properties, "route"))
	assert.ElementsMatch(t, stringEnum([]Route{
		RouteGeneral,
		RouteOutOfScope,
		RouteNeedsClarification,
		RoutePlatform,
		RouteServices,
		RouteCluster,
		RouteDeployments,
		RouteDiagnostics,
		RouteLookups,
	}), routeSchema["enum"])

	capabilitiesSchema := requireSchemaMap(t, requireSchemaProperty(t, properties, "capabilities"))
	capabilityItems := requireSchemaMap(t, capabilitiesSchema["items"])
	assert.ElementsMatch(t, stringEnum([]Capability{
		CapabilityServiceContext,
		CapabilityServiceRuntime,
		CapabilityServiceOperations,
		CapabilityCluster,
		CapabilityDockerEvents,
		CapabilityResourceProfiles,
		CapabilityDeploymentHistory,
		CapabilityAlertManagement,
		CapabilityDeploymentSync,
		CapabilityPauseSync,
		CapabilityRegistry,
		CapabilityExternalRelease,
		CapabilityDNS,
		CapabilityTLS,
		CapabilityMetrics,
		CapabilityPlatformDiagnostics,
		CapabilityConfiguration,
		CapabilityArtifactHistory,
		CapabilityIncidentHistory,
	}), capabilityItems["enum"])

	operationSchema := requireSchemaMap(t, requireSchemaProperty(t, properties, "operation"))
	variants, ok := operationSchema["anyOf"].([]any)
	require.True(t, ok)
	require.Len(t, variants, 2)
	assert.Equal(t, map[string]any{"type": "null"}, requireSchemaMap(t, variants[0]))
	operationVariant := requireSchemaMap(t, variants[1])
	operationProperties := requireSchemaProperties(t, operationVariant["properties"])
	typeSchema := requireSchemaMap(t, requireSchemaProperty(t, operationProperties, "type"))
	assert.ElementsMatch(t, stringEnum(allOperationTypes), typeSchema["enum"])
	replicasSchema := requireSchemaMap(t, requireSchemaProperty(t, operationProperties, "replicas"))
	replicasOptions, optionsOK := replicasSchema["anyOf"].([]any)
	require.True(t, optionsOK)
	require.Len(t, replicasOptions, 2)
	assert.Equal(t, map[string]any{"type": "integer"}, requireSchemaMap(t, replicasOptions[0]))
	assert.Equal(t, map[string]any{"type": "null"}, requireSchemaMap(t, replicasOptions[1]))
	assert.Equal(t, []string{"type", "target", "replicas", "scope", "expires_at"}, operationVariant["required"])
	assert.Equal(t, false, operationVariant["additionalProperties"])
	assert.Equal(t, false, schema["additionalProperties"])
	assert.Equal(t, []string{"route", "capabilities", "operation", "scoped_request"}, schema["required"])
}

func TestRouteDecisionSchemaPreservesSerializedPropertyOrder(t *testing.T) {
	testCases := []struct {
		name    string
		marshal func(any) ([]byte, error)
	}{
		{name: "encoding/json", marshal: jsonv1.Marshal},
		{name: "encoding/json/v2", marshal: func(value any) ([]byte, error) {
			return jsonv2.Marshal(value)
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			schemaJSON, err := testCase.marshal(routeDecisionSchema())
			require.NoError(t, err)

			propertiesJSON := requireRawJSONField(t, schemaJSON, "properties")
			assert.Equal(t,
				[]string{"route", "capabilities", "operation", "scoped_request"},
				requireJSONObjectKeys(t, propertiesJSON),
			)

			operationJSON := requireRawJSONField(t, propertiesJSON, "operation")
			var operationVariants []jsonv1.RawMessage
			require.NoError(t, jsonv1.Unmarshal(requireRawJSONField(t, operationJSON, "anyOf"), &operationVariants))
			require.Greater(t, len(operationVariants), 1)
			for index, variantJSON := range operationVariants[1:] {
				variantPropertiesJSON := requireRawJSONField(t, variantJSON, "properties")
				propertyNames := requireJSONObjectKeys(t, variantPropertiesJSON)
				var required []string
				require.NoError(t, jsonv1.Unmarshal(requireRawJSONField(t, variantJSON, "required"), &required))
				assert.Equal(t, required, propertyNames, "operation.anyOf[%d]", index+1)
				require.NotEmpty(t, propertyNames)
				assert.Equal(t, "type", propertyNames[0], "operation.anyOf[%d]", index+1)
			}
		})
	}
}

func requireSchemaMap(t *testing.T, value any) map[string]any {
	t.Helper()
	result, ok := value.(map[string]any)
	require.True(t, ok)
	return result
}

func requireSchemaProperties(t *testing.T, value any) orderedProperties {
	t.Helper()
	result, ok := value.(orderedProperties)
	require.True(t, ok)
	return result
}

func requireSchemaProperty(t *testing.T, properties orderedProperties, name string) any {
	t.Helper()
	for _, property := range properties {
		if property.name == name {
			return property.value
		}
	}
	require.FailNow(t, "schema property not found", name)
	return nil
}

func requireRawJSONField(t *testing.T, objectJSON []byte, name string) jsonv1.RawMessage {
	t.Helper()
	var fields map[string]jsonv1.RawMessage
	require.NoError(t, jsonv1.Unmarshal(objectJSON, &fields))
	field, ok := fields[name]
	require.True(t, ok, "JSON field %q is missing", name)
	return field
}

func requireJSONObjectKeys(t *testing.T, objectJSON []byte) []string {
	t.Helper()
	decoder := jsonv1.NewDecoder(bytes.NewReader(objectJSON))
	token, err := decoder.Token()
	require.NoError(t, err)
	require.Equal(t, jsonv1.Delim('{'), token)

	keys := make([]string, 0)
	for decoder.More() {
		key, err := decoder.Token()
		require.NoError(t, err)
		name, ok := key.(string)
		require.True(t, ok)
		keys = append(keys, name)
		var value jsonv1.RawMessage
		require.NoError(t, decoder.Decode(&value))
	}
	_, err = decoder.Token()
	require.NoError(t, err)
	return keys
}

func timePointer(value time.Time) *time.Time {
	return &value
}

type recordingCompleter struct {
	response llm.CompletionResponse
	requests []llm.CompletionRequest
}

func (c *recordingCompleter) Complete(_ context.Context, request llm.CompletionRequest) (llm.CompletionResponse, error) {
	c.requests = append(c.requests, request)
	return c.response, nil
}
