package router

import json "encoding/json"

const (
	routeDecisionSchemaName        = "route_decision"
	routeDecisionSchemaDescription = "Routing decision for a swarm-deploy assistant request"
)

type schemaProperty struct {
	name  string
	value any
}

type orderedProperties []schemaProperty

func (properties orderedProperties) MarshalJSON() ([]byte, error) {
	result := []byte{'{'}
	for index, property := range properties {
		if index > 0 {
			result = append(result, ',')
		}
		name, err := json.Marshal(property.name)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(property.value)
		if err != nil {
			return nil, err
		}
		result = append(result, name...)
		result = append(result, ':')
		result = append(result, value...)
	}
	return append(result, '}'), nil
}

func routeDecisionSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": orderedProperties{
			{name: "route", value: map[string]any{
				"type": "string",
				"enum": stringEnum(allRoutes),
			}},
			{name: "capabilities", value: map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "string",
					"enum": stringEnum(allCapabilities),
				},
			}},
			{name: "operation", value: map[string]any{
				"anyOf": operationSchemas(),
			}},
			{name: "scoped_request", value: map[string]any{
				"type": "string",
			}},
		},
		"required":             []string{"route", "capabilities", "operation", "scoped_request"},
		"additionalProperties": false,
	}
}

func operationSchemas() []any {
	return []any{
		map[string]any{"type": "null"},
		operationObject(
			orderedProperties{
				{name: "type", value: map[string]any{
					"type": "string",
					"enum": stringEnum([]OperationType{
						OperationServiceRestart,
						OperationServiceSelfHealEnable,
						OperationServiceSelfHealDisable,
						OperationServiceImagePin,
					}),
				}},
				{name: "target", value: map[string]any{"type": "string"}},
			},
			[]string{"type", "target"},
		),
		operationObject(
			orderedProperties{
				{name: "type", value: operationTypeSchema(OperationServiceReplicasSet)},
				{name: "target", value: map[string]any{"type": "string"}},
				{name: "replicas", value: nullableNonNegativeIntegerSchema()},
			},
			[]string{"type", "target", "replicas"},
		),
		operationObject(
			orderedProperties{{name: "type", value: operationTypeSchema(OperationDeploySync)}},
			[]string{"type"},
		),
		operationObject(
			orderedProperties{
				{name: "type", value: operationTypeSchema(OperationSyncPauseSet)},
				{name: "target", value: map[string]any{"type": "string"}},
				{name: "scope", value: map[string]any{
					"type": "string",
					"enum": []string{"stack", "service"},
				}},
				{name: "expires_at", value: map[string]any{
					"anyOf": []any{
						map[string]any{"type": "string", "format": "date-time"},
						map[string]any{"type": "null"},
					},
				}},
				{name: "replicas", value: nullableNonNegativeIntegerSchema()},
			},
			[]string{"type", "target", "scope", "expires_at", "replicas"},
		),
		operationObject(
			orderedProperties{
				{name: "type", value: operationTypeSchema(OperationSyncPauseResume)},
				{name: "target", value: map[string]any{"type": "string"}},
				{name: "scope", value: map[string]any{
					"type": "string",
					"enum": []string{"stack", "service"},
				}},
			},
			[]string{"type", "target", "scope"},
		),
	}
}

func operationObject(properties orderedProperties, required []string) map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           properties,
		"required":             required,
		"additionalProperties": false,
	}
}

func operationTypeSchema(operation OperationType) map[string]any {
	return map[string]any{"type": "string", "enum": stringEnum([]OperationType{operation})}
}

func nonNegativeIntegerSchema() map[string]any {
	return map[string]any{"type": "integer", "minimum": 0}
}

func nullableNonNegativeIntegerSchema() map[string]any {
	return map[string]any{
		"anyOf": []any{
			nonNegativeIntegerSchema(),
			map[string]any{"type": "null"},
		},
	}
}

func stringEnum[T ~string](values []T) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, string(value))
	}
	return result
}
