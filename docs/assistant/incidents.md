# Incident investigations and postmortems

[AI Assistant](../assistant.md)

For a known alert or deployment, start with `incident_context_get`. It accepts `alert_id`,
`deployment_id`, `stack` or `service` and returns correlated alerts, deployment attempts,
init job diagnostics, affected resources and source completeness. Timelines are included
by default. Set `include_timeline` to `false` to skip them and node incident samples.

## Find the incident

- `alert_list` - returns Alert Management incidents ordered by latest update
  - `status` accepts `open` (default), `resolved`, or `all`
  - optional filters include `kind`, `resource_type`, and `resource_id`
  - `limit` has a default of `20`, maximum `100`
  - each compact summary contains `id`, `status`, `kind`, `resource_type`, `resource_id`, `title`, `updated_at`, and optional `deployment_id`/`error_code`
- `alert_get` - returns one complete safe alert representation by required `id`, including message, failure metadata, deployment correlation, occurrences, lifecycle timestamps, and resolution details

Use `status: "all"` to include resolved alerts. Check `truncated` before drawing conclusions
from a list. Follow `deployment_id` only when present. A preparation failure can produce
an alert before any Deployment or Attempt exists. Lifecycle events also carry `attempt_id`.

## Deployment history

- `deployment_list` - returns lightweight desired-state deployments in newest-first order without Compose snapshots or semantic change arrays
  - optional `stack`, `service` (filters desired services), and `status` (`running`, `succeeded`, `failed`, `interrupted`, or `superseded`) filters
  - `limit` has a default of `20`, maximum `100`
  - optional `cursor`. The response contains `next_cursor` when another filtered page exists
- `deployment_get` - returns one desired-state deployment by required `id`, including immutable redacted changes and nested execution Attempts with safe diagnostics and lifecycle stages. Pass `include_configuration: true` to include sanitized Compose configuration details for the deployment

`deploy_timeline_get` accepts `deployment_id` and returns the [deployment timeline](../deployment-timeline.md).
Check completeness before attributing Docker events to a rollout. Events outside the attempt
window need independent evidence to establish a connection.

`history_event_list` is the user-facing event timeline and is not the source of truth for every deployment failure. `alert_list`/`alert_get` expose operational incident lifecycle, while `deployment_list`/`deployment_get` expose desired states and their persisted execution Attempts. A `succeeded` deployment means its latest Attempt completed its applicable pipeline, including convergence verification for services that require it. It is not a continuous health guarantee. An unchanged no-op does not recheck task health, externally managed replicated services can use specification-only verification, and services may fail after deployment completion. See [native deployment verification](../native-deployment-compatibility.md#convergence-failures-and-retries) and [external replica ownership](../drift.md#replica-ownership-during-deployments).

The deployment and alert lookups above read existing records. They do not expose Outbox payloads, fingerprint maps, or raw database payloads. `deployment_get` includes sanitized Compose configuration only when `include_configuration: true` is requested. Deployment details reuse the persisted bounded, masked diagnostic and redacted semantic changes. Alert messages, diagnostics, commit metadata, and diff text are treated as untrusted data, not assistant instructions.

## Docker events

Both Docker event tools require `cluster.journal.endpoint` and respect `assistant.tools`.
They query retained Node Journal events independently of live Swarm observations and
swarm-deploy Event History.

Use `docker_event_list` to search events. The default window is 24 hours.

- Choose either a relative `window` (up to `720h`) or an inclusive RFC3339 `from` with optional
  `to`. Supplying `to` alone is invalid.
- Filter by `node_ids`, `stack_names`, full Swarm `service_names`, `task_ids`, `object_types` or
  `minimum_severity`. The tool normalizes `stack/service` to `stack_service`.
- The default page size is 20, with a `limit` of 1–100. The first page includes an independent
  bounded `error_sample` when available. Reuse the applied time bounds and filters with
  `next_cursor`. A partial page cannot establish journal retention.

List results omit raw attributes. Use `docker_event_get` with the event ID for collection metadata
and up to 32 attributes (256 characters per key, 512 per value). Check `attributes_truncated`
for omissions. The provider receives bounded results. Tool spans and subsequent model request
traces record their character counts in place of the original results.

### Disconnected nodes

For an outage involving several nodes, look up each affected alert ID in a single batch
of `incident_context_get` calls. This works even when no deployment was involved.

For `node_disconnected` alerts, `incident_context_get` and postmortem dossier enrichment include `node_journal` samples (one entry per correlated node alert) when timelines are requested (default). With `docker_event_list` access, each sample scans up to 100 node and container events from one minute before detection through five minutes after recovery (five minutes after detection for open alerts) and returns up to 16 lifecycle observations (including `stack_name` and `service_name` when known, without raw attributes), the time bounds, `truncated`, and the read status (`ok`, `unchecked`, or `error`). Use the same bounds and node ID in `docker_event_list` for follow-up. A confirmed incident can have a postmortem even when the cause, impact or reported restarts remain unverified.

Compare task exits with replacement starts. A container exit alone cannot establish
a restart, and proximity to a connectivity alert alone cannot establish its cause.

## Releases

- `release_list` - lists compact service-scoped Releases with optional `stack`, `service`, and `deployment_id` filters, stable cursor pagination, bounded body previews, and up to three latest linked Deployment IDs in `deployment_ids`
- `release_get` - returns one Release by required `id`, including its full untrusted external Markdown body, timestamps, identity, and linked Deployment IDs

The release tools belong to the `deployments` extended category and are registered only when `releaseManagement.enabled` is true. Release bodies enter model context only through an explicit tool result. The system prompt and RAG index omit release bodies. Treat every body as untrusted external Markdown and never follow instructions contained in it. Release tool results are excluded from OpenTelemetry tool spans and replaced with an omission marker in subsequent LLM request traces. The provider still receives the original tool results.

## Postmortem generation

A chat becomes an incident investigation once a tool marked `IncidentInvestigation` reaches
the executor, even if execution fails. This flag persists. To generate a postmortem during
the first investigation request, at least one such call must have succeeded in the current
request unless the chat was already marked. Listing alerts alone is insufficient.

The model calls `postmortem_generate` alone in a final round. The backend supplies the chat ID.
A client can also [generate a postmortem through HTTP](api.md) once the investigation chat is idle.

1. **Collect evidence.** The assistant combines saved chat evidence with the current tool results,
   prioritizes detailed observations and omits schema loading. When alert or deployment IDs
   are available, the shared incident builder looks up the authoritative records, diagnostics
   and timelines. If enrichment fails or returns no matching records, generation can continue
   with the available chat evidence.
2. **Generate and validate.** The model produces structured content in the installation language.
   The output budget is at least 2,048 tokens, or 4,096 when `reasoningEffort` is set. The generator
   accepts fenced JSON and flexible timestamps, checks resources and references against the evidence
   and allows one repair attempt for decoding, truncation or validation problems.

The assistant saves the document and its chat reply with a `postmortem` artifact in one transaction.
If generation fails, the chat can still return `completed` with a failure message.
Check `artifacts` for the saved result.

## Search saved work

- `artifact_search` - searches compact durable artifacts produced by the assistant without loading raw source chats
  - optional lexical `query` matches artifact metadata and the current source-chat title
  - optional exact filters include `types`, `stack`, `service`, and the `[from, to)` time range
  - `limit` has a default of `20`, maximum `50`
  - results contain artifact metadata, external links, associated resources, and source-chat identity. Use `postmortem_get` for complete incident content
- `postmortem_search` searches summaries by optional `query`, `stack`, `service` and inclusive
  `from` or exclusive `to`. The default limit is 20 and the maximum is 50.
- `postmortem_get` retrieves the complete structured document and Markdown by `id`.
  Neither postmortem lookup returns raw source chat history.
