# {{ .Title }}

- {{ t "export.id" }}: {{ code .ID }}
- {{ t "export.created" }}: {{ date .CreatedAt }}
- {{ t "export.updated" }}: {{ date .UpdatedAt }}
{{- with .Usage }}
- {{ t "export.total" }}: {{ .TotalTokens }}
- {{ t "export.input" }}: {{ .InputTokens }}
- {{ t "export.output" }}: {{ .OutputTokens }}
{{- end }}

[{{ t "export.open" }}]({{ chatURL .ID }})
{{- range .Messages }}
{{- if eq .Role "user" }}

---
{{- end }}

## {{ t (printf "export.%s" .Role) }}{{ if not .CreatedAt.IsZero }} · {{ date .CreatedAt }}{{ end }}

{{ content . }}
{{- range .Navigation }}{{ if eq .Type "cron_history" }}

[{{ t "navigation.cron_history" }}]({{ cronHistoryURL .Stack .Service .RunID }}){{ with .RunID }} · {{ t "export.run_id" }}: {{ code . }}{{ end }}
{{- end }}{{ end }}
{{- with .Selection }}{{ with .Options }}

**{{ t "export.options" }}**
{{ range . }}
- {{ .Label }}{{ with .Description }} — {{ . }}{{ end }}
{{- end }}
{{- end }}{{ end }}
{{- with .Activity }}

**{{ t "export.activity" }}**
{{ range . }}
- {{ .Title }} · {{ t (printf "activity.status.%s" .Status) }}{{ if .DurationMS }} · {{ .DurationMS }} {{ t "activity.ms" }}{{ end }}
{{- end }}
{{- else with .LegacyActivity }}

**{{ t "export.activity" }}**
{{ range . }}
- {{ . }}
{{- end }}
{{- end }}
{{- with .Artifacts }}

**{{ t "export.artifacts" }}**
{{ range . }}
- {{ $url := artifactURL $.ID . }}{{ if $url }}[{{ .Label }}]({{ $url }}){{ else }}{{ .Label }}{{ end }}{{ with .ID }} ({{ code . }}){{ end }}{{ with .Summary }} — {{ . }}{{ end }}
{{- end }}
{{- end }}
{{- end }}
{{- with .ActiveRequest }}

_{{ t "export.pending" }}_
{{- with .Progress }}
- {{ . }}
{{- end }}
{{- range .Activity }}
- {{ .Title }} · {{ t (printf "activity.status.%s" .Status) }}{{ if .DurationMS }} · {{ .DurationMS }} {{ t "activity.ms" }}{{ end }}
{{- end }}
{{- end }}
