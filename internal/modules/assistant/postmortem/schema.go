package postmortem

var generatorJSONSchema = map[string]any{
	"type": "object", "additionalProperties": false,
	"required": []string{
		"title", "summary", "resources", "impact", "timeline", "root_cause", "resolution",
		"corrective_actions", "references", "markdown", "incident_started_at", "incident_ended_at",
	},
	"properties": map[string]any{
		"title":   map[string]any{"type": "string"},
		"summary": map[string]any{"type": "string"},
		"resources": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"stack", "service"},
			"properties": map[string]any{
				"stack": map[string]any{"type": "string"}, "service": map[string]any{"type": "string"},
			},
		}},
		"impact": map[string]any{"type": "string"},
		"timeline": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"at", "description", "assumption"},
			"properties": map[string]any{
				"at": nullableDateTimeSchema(), "description": map[string]any{"type": "string"},
				"assumption": map[string]any{"type": "boolean"},
			},
		}},
		"root_cause": map[string]any{"type": "string"},
		"resolution": map[string]any{"type": "string"},
		"corrective_actions": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"description", "status", "owner", "due_at"},
			"properties": map[string]any{
				"description": map[string]any{"type": "string"},
				"status": map[string]any{"type": "string", "enum": []string{
					"unknown", "planned", "in_progress", "completed",
				}},
				"owner": map[string]any{"type": "string"}, "due_at": nullableDateTimeSchema(),
			},
		}},
		"references": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"alert_ids", "deployment_ids"},
			"properties": map[string]any{
				"alert_ids":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"deployment_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
		},
		"markdown":            map[string]any{"type": "string"},
		"incident_started_at": nullableDateTimeSchema(),
		"incident_ended_at":   nullableDateTimeSchema(),
	},
}

func nullableDateTimeSchema() map[string]any {
	return map[string]any{"anyOf": []any{
		map[string]any{"type": "string", "format": "date-time"}, map[string]any{"type": "null"},
	}}
}
