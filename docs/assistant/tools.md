# Assistant tool reference

[AI Assistant](../assistant.md)

Use the exact names below in [`assistant.tools`](configuration.md#tool-access).
Availability depends on the configured integrations. The [executor](../../internal/modules/assistant/tools/executor.go)
registers local tools. The [engine](lifecycle.md#loading-tools) controls which schemas the model sees.

[Core tools](#core-tools) · [Extended tools](#extended-tools) · [Operations](#operations) · [Security and controls](#security-and-controls)

## Core tools

The first model request includes the permitted core schemas.

| Name | Purpose |
| --- | --- |
| `target_resolve` | Resolve a service or stack by name, domain or description using the [catalog and RAG](rag.md), GitOps and open alerts. |
| `service_health_get` | Diagnose one stack service using [health flags and source status](diagnostics.md#service-health). |
| `service_spec_get` | Read service metadata and the current and previous Swarm specifications. |
| `service_task_list` | List current and terminal tasks, newest first. See [task pagination](diagnostics.md#tasks-and-logs). |
| `service_logs_get` | Read [service logs](diagnostics.md#tasks-and-logs) with time bounds and pagination. |
| `alert_list` | List incidents by latest update. See [alert filters](incidents.md#find-the-incident). |
| `incident_context_get` | Correlate alerts, deployment attempts, diagnostics and optional timelines for a target or ID. |
| `deployment_list` | Page through desired-state deployments, newest first. |
| `deployment_get` | Read one deployment by `id` with changes, attempts and optional sanitized Compose details. |
| `deploy_timeline_get` | Read the [deployment timeline](../deployment-timeline.md) by `deployment_id`, including Git, init jobs, attempts and correlated events. |
| `docker_event_list` | Search [retained Docker events](incidents.md#docker-events) when Node Journal is configured. |
| `postmortem_generate` | Generate or update a [postmortem](incidents.md#postmortem-generation) for the current chat in a separate final call. |

## Extended tools

Pass individual names or categories to `tool_load`. The next request includes the permitted
schemas. For example, `{"names":["network"]}` loads the available DNS, HTTP and TLS checks.

| Category | Name | Purpose |
| --- | --- | --- |
| `cluster` | `swarm_node_list` | Read the latest persisted Swarm node snapshot. |
| `cluster` | `docker_network_list` | Inspect networks, drivers, scope, labels and internal, attachable and ingress flags. |
| `cluster` | `docker_plugin_list` | List plugin IDs, names, descriptions, enabled state, references and capabilities. |
| `cluster` | `docker_secret_list` | List secret metadata including IDs, names, timestamps, drivers and labels. |
| `deployments` | `release_list` | List [service releases](incidents.md#releases) with body previews and linked deployments. |
| `deployments` | `release_get` | Read a release by `id`, including its full external Markdown body. |
| `deployments` | `sync_pause_get` | Inspect direct and effective [Pause Sync](operations.md#pause-sync) state for a service or stack. |
| `events` | `history_event_list` | Read the swarm-deploy [event history](../event-history.md). |
| `events` | `docker_event_get` | Read one retained Docker event by ID with bounded attributes. Requires Node Journal. |
| `git` | `git_repository_diagnostics` | Check [repository health](diagnostics.md#git-repository-diagnostics), last observed remote availability and the associated alert. |
| `git` | `git_commit_list` | List recent commits. The default `limit` is 10. |
| `git` | `git_commit_diff` | Read semantic Compose changes by stack and service for a given `commit`. |
| `incidents` | `alert_get` | Read a specific alert by `id`, including findings, timestamps and resolution. |
| `incidents` | `artifact_search` | Search [saved artifacts](incidents.md#search-saved-work) and their source chat metadata. |
| `incidents` | `postmortem_search` | Find compact summaries of earlier incidents. |
| `incidents` | `postmortem_get` | Read a saved postmortem by `id`, including structured fields and Markdown. |
| `incidents` | `recommendation_list` | List stored deployment recommendations, optionally filtered by `stack`. |
| `network` | `dns_name_resolve` | Resolve a DNS name to IP addresses. |
| `network` | `service_webroute_ping` | Check the service's cataloged web routes and return HTTP results for each. |
| `network` | `tls_certificate_check` | Check a [live TLS endpoint](diagnostics.md#tls-certificate-checks) against the system trust store. |
| `platform` | `date` | Read the time in the [installation timezone](configuration.md#calendar-timezone) or a specified IANA zone. |
| `platform` | `swarm_deploy_config_get` | Read selected [running configuration](diagnostics.md#running-configuration) fields. |
| `platform` | `self_metrics_list` | Read internal `swarm_deploy_*` Prometheus metrics. |
| `platform` | `outbox_status_get` | Check [durable event delivery](diagnostics.md#outbox-health) and inspect bounded problem samples. |
| `registry` | `registry_image_version_get` | Resolve a tag and digest for an image in Docker Hub or a compatible registry. |
| `registry` | `external_repository_release_latest_get` | Look up the latest published release for a repository URL supported by a configured Git hosting provider. |
| `resources` | `get_service_resource_profile` | Inspect [resource usage](diagnostics.md#resource-usage), limits, throttling, OOM events and placement headroom. |
| `resources` | `get_container_timeline` | Inspect CPU and memory history for one task or container. |
| `resources` | `get_node_top_consumers` | Find the ten largest consumers on a node. |
| `services` | `service_list` | Page through [catalog entries](diagnostics.md#service-lookup) with ownership and web routes. |
| `services` | `service_task_logs_get` | Read bounded task logs with JSON or logfmt parsing, level filters and time bounds. |
| `services` | `dependency_graph_get` | Inspect nodes, endpoints and direct dependencies inferred from service environment variables. |

The `resources` tools require Node Journal resource profiles. The `release_list` and `release_get`
tools require `releaseManagement.enabled: true`. External release lookup uses the Git hosting provider independently.

## Operations

The model cannot call these tools directly or load them with `tool_load`. Use their names
to configure the allowlist. See [operations and confirmation](operations.md) for execution details.

| Name | Effect after confirmation |
| --- | --- |
| `service_restart_trigger` | Scale a service to zero and restore its previous replica count. |
| `service_replicas_set` | Change a service's desired replica count in Swarm. |
| `deploy_sync_trigger` | Request a manual GitOps sync. |
| `sync_pause_set` | Create or change a stack or service pause. |
| `sync_pause_resume` | Remove a direct stack or service pause. |
| `service_self_heal_enable` | Propose enabling automatic drift repair for a managed service in Git. |
| `service_self_heal_disable` | Propose disabling automatic drift repair for a managed service in Git. |
| `service_image_pin` | Propose pinning the Git image to the running digest. |

## Security and controls

| Name | Availability and effect |
| --- | --- |
| `assistant_prompt_injection_report` | Always available. Reports a suspected injection and ends the request on success. |

The engine supplies three additional controls outside the built-in tool registry.

- `tool_load` attaches permitted extended schemas when the catalog contains extended tools.
- `operation_prepare` stages one allowed change in a writable chat.
- `operation_blocked` returns a structured refusal in a read-only chat.
