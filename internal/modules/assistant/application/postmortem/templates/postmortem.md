{{- $empty := printf "_%s_" (t "postmortem.empty") -}}
# {{ trim .Title }}

## {{ t "postmortem.section.summary" }}

{{ or (trim .Summary) $empty }}

## {{ t "postmortem.section.resources" }}

{{ range resources .Resources }}- {{ code . }}
{{ else }}{{ $empty }}{{ end }}

## {{ t "postmortem.section.impact" }}

{{ or (trim .Impact) $empty }}

## {{ t "postmortem.section.timeline" }}

{{ range .Timeline }}- {{ with .At }}{{ code (date .) }} — {{ end }}{{ trim .Description }}{{ if .Assumption }} _({{ t "postmortem.assumption" }})_{{ end }}
{{ else }}{{ $empty }}{{ end }}

## {{ t "postmortem.section.root_cause" }}

{{ or (trim .RootCause) $empty }}

## {{ t "postmortem.section.resolution" }}

{{ or (trim .Resolution) $empty }}

## {{ t "postmortem.section.corrective_actions" }}

{{ range .CorrectiveActions }}- {{ trim .Description }}
  - **{{ t "postmortem.field.status" }}:** {{ t (printf "postmortem.status.%s" .Status) }}
{{ with trim .Owner }}  - **{{ t "postmortem.field.owner" }}:** {{ . }}
{{ end }}{{ with .DueAt }}  - **{{ t "postmortem.field.due_at" }}:** {{ code (date .) }}
{{ end }}{{ else }}{{ $empty }}{{ end }}

## {{ t "postmortem.section.references" }}

- **{{ t "postmortem.field.alert_ids" }}:** {{ or (ids .References.AlertIDs) $empty }}
- **{{ t "postmortem.field.deployment_ids" }}:** {{ or (ids .References.DeploymentIDs) $empty }}


## {{ t "postmortem.section.incident_period" }}

- **{{ t "postmortem.field.started_at" }}:** {{ with .IncidentStartedAt }}{{ code (date .) }}{{ else }}{{ $empty }}{{ end }}
- **{{ t "postmortem.field.ended_at" }}:** {{ with .IncidentEndedAt }}{{ code (date .) }}{{ else }}{{ $empty }}{{ end }}
