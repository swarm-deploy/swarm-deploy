# Assistant tools

[AI Assistant](../assistant.md)

Use these names to build an [allowlist](configuration.md#tool-access). A tool must also
have its integration enabled. The [request lifecycle](lifecycle.md#loading-tools) explains
how the model discovers and loads tools.

## Core tools

The first model request includes the permitted tools for common tasks.

| Task | Tools |
| --- | --- |
| Identify a service or stack | `target_resolve` |
| Inspect current health and runtime | `service_health_get`, `service_spec_get`, `service_task_list`, `service_logs_get` |
| Investigate an incident | `alert_list`, `incident_context_get`, `docker_event_list` |
| Trace a deployment | `deployment_list`, `deployment_get`, `deploy_timeline_get` |
| Save the investigation | `postmortem_generate` |

## Extended tools

The model can load a whole category or a single tool. For example, loading `network`
makes the permitted DNS, HTTP and TLS checks available together.

| Category | Tools |
| --- | --- |
| `cluster` | `swarm_node_list`, `docker_network_list`, `docker_plugin_list`, `docker_secret_list` |
| `cron` | `cron_job_list`, `cron_run_list`, `cron_run_get` |
| `deployments` | `release_list`, `release_get`, `sync_pause_get` |
| `events` | `history_event_list`, `docker_event_get` |
| `git` | `git_repository_diagnostics`, `git_commit_list`, `git_commit_diff` |
| `incidents` | `alert_get`, `artifact_search`, `postmortem_search`, `postmortem_get`, `recommendation_list` |
| `network` | `dns_name_resolve`, `service_webroute_ping`, `tls_certificate_check` |
| `platform` | `date`, `swarm_deploy_config_get`, `self_metrics_list`, `outbox_status_get` |
| `registry` | `registry_image_version_get`, `external_repository_release_latest_get` |
| `resources` | `get_service_resource_profile`, `get_container_timeline`, `get_node_top_consumers` |
| `services` | `service_list`, `service_task_logs_get`, `dependency_graph_get` |

Docker events and resource profiles require Node Journal (`cluster.journal.endpoint`).
For `release_list` and `release_get`, enable [Release Management](../release-management.md).
External release lookup uses the configured Git hosting provider independently.
Cron tools require Cron Controller (`cron.endpoint`) and give read-only access to projected
history and artifacts; manual job launches go through `cron_job_start` with confirmation.
Operators can also start a manual run from Realtime.
Cron tool results are omitted from telemetry tool-result payloads.

### Preview stack deletion

Ask “What would be removed with monitoring?” to use the read-only
`stack_deletion_preview` tool. It reports the proposed Git changes or the
current request, live targets, protected resources and blockers.

## Reading logs

`service_logs_get` and `service_task_logs_get` default to `mode="summary"`. Each call groups
only the selected window. The task tool applies its level and attribute filters before grouping
and reports `level_counts` over the entire inspected window. Set `parse=true` to use these filters.

- Groups keep severity, stream and diagnostic fields separate. Request, trace, span and
  pipeline run IDs, durations, latency and elapsed times may vary. In message text, leading
  timestamps, UUIDs, IPv4 addresses and long numeric ID suffixes can vary too.
- Each group shows its count, first and last times, and one recent example. Its variable
  values describe that example only. Long structured examples can show selected fields,
  such as HTTP status, the failing pipeline step and the error cause. Later model calls
  keep one priority example when compacting the result.
  Unusable application timestamps fall back to Docker time.
- The summary has a 4 KiB JSON budget. The assistant prioritizes fatal and error groups,
  including Go text logs, error fields and HTTP 5xx responses reported via `req_status`
  or other supported status fields.
  Check `truncated` and `summary.total_groups` for shortened or omitted evidence.
- Use `mode="raw"` for exact lines, stack traces and ordering. Narrow the Docker time range
  when output is truncated. Raw service pages retain up to 16 KiB of the latest lines.
  For older service logs, pass `next_until` as `until`. The cursor uses Docker timestamps.
  Raw pages keep lines with the same timestamp together when possible. If a single
  timestamp exceeds the line or byte limit, `truncation_reason="partial_timestamp"`
  means that the cursor skips the remaining lines at that timestamp.

## Operations

Allow each change by name. These operations require [explicit confirmation](operations.md)
and cannot be called directly by the model.

| Scope | Operations |
| --- | --- |
| Live service | `service_restart_trigger`, `service_replicas_set` |
| Cron jobs | `cron_job_start` |
| GitOps synchronization | `deploy_sync_trigger`, `sync_pause_set`, `sync_pause_resume` |
| Git proposals | `service_self_heal_enable`, `service_self_heal_disable`, `service_image_pin` |
| Stack deletion | `stack_delete_propose`, `stack_delete_confirm`, `stack_orphan` |

“Delete stack monitoring” prepares the Git change. Confirm the proposal,
apply it to the tracked branch and wait for sync. Then ask “Confirm deletion
of monitoring” or “Keep monitoring unmanaged”. Each write uses a separate
`operation_prepare` confirmation for the named stack. The confirm operation
also prepares a retry after failure. If the review expires or targets change,
request a new plan. Enable only the operations needed in the allowlist.
Read-only sessions can inspect the plan.

## Security and controls

The security tool `assistant_prompt_injection_report` is always available.
The engine supplies `tool_load` for schema loading, `operation_prepare` for permitted
changes and `operation_blocked` for refusals in read-only chats. These controls do not
need allowlist entries.
