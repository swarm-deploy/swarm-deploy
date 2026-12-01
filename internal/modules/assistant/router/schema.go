package router

const (
	routeDecisionSchemaName        = "route_decision"
	routeDecisionSchemaDescription = "Routing decision for a swarm-deploy assistant request"
)

var routeDecisionSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"route": map[string]any{
			"type": "string",
			"enum": stringEnum(allRoutes),
		},
		"capabilities": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "string",
				"enum": stringEnum(allCapabilities),
			},
		},
		"operation": map[string]any{
			"anyOf": operationSchemas(),
		},
		"scoped_request": map[string]any{
			"type": "string",
		},
	},
	"required":             []string{"route", "capabilities", "operation", "scoped_request"},
	"additionalProperties": false,
}

func operationSchemas() []any {
	return []any{
		map[string]any{"type": "null"},
		operationObject(
			map[string]any{
				"type": map[string]any{
					"type": "string",
					"enum": stringEnum([]OperationType{
						OperationServiceRestart,
						OperationServiceSelfHealEnable,
						OperationServiceSelfHealDisable,
						OperationServiceImagePin,
					}),
				},
				"target": map[string]any{"type": "string"},
			},
			[]string{"type", "target"},
		),
		operationObject(
			map[string]any{
				"type":     operationTypeSchema(OperationServiceReplicasSet),
				"target":   map[string]any{"type": "string"},
				"replicas": nullableNonNegativeIntegerSchema(),
			},
			[]string{"type", "target", "replicas"},
		),
		operationObject(
			map[string]any{"type": operationTypeSchema(OperationDeploySync)},
			[]string{"type"},
		),
		operationObject(
			map[string]any{
				"type":   operationTypeSchema(OperationSyncPauseSet),
				"target": map[string]any{"type": "string"},
				"scope": map[string]any{
					"type": "string",
					"enum": []string{"stack", "service"},
				},
				"expires_at": map[string]any{
					"anyOf": []any{
						map[string]any{"type": "string", "format": "date-time"},
						map[string]any{"type": "null"},
					},
				},
				"replicas": nullableNonNegativeIntegerSchema(),
			},
			[]string{"type", "target", "scope", "expires_at", "replicas"},
		),
		operationObject(
			map[string]any{
				"type":   operationTypeSchema(OperationSyncPauseResume),
				"target": map[string]any{"type": "string"},
				"scope": map[string]any{
					"type": "string",
					"enum": []string{"stack", "service"},
				},
			},
			[]string{"type", "target", "scope"},
		),
	}
}

func operationObject(properties map[string]any, required []string) map[string]any {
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
