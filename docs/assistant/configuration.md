# Assistant configuration

[AI Assistant](../assistant.md)

Add the following settings to your swarm-deploy configuration. Mount the token file
where the swarm-deploy process can read it.

```yaml
system:
  language: en
  timezone: UTC
assistant:
  enabled: true
  tools: []
  systemPrompt: ""
  model:
    name: gpt-4o-mini
    openai:
      baseUrl: https://api.openai.com/v1
      apiTokenPath: /run/secrets/openai_api_token
      temperature: "0.2"
      maxTokens: 800
```

## Storage

Chat history, artifacts, postmortems, and the RAG cache share the main SQLite
file by default. Set `database.assistant.dsn` to use a separate persistent file.
Relative paths resolve from the configuration directory. Selecting a new file
starts with empty history. See [SQLite storage](../operations/sqlite.md#schema-lifecycle)
before switching an existing installation.

If the dedicated file fails to initialize, the assistant returns HTTP 503 and
GitOps keeps running. [Restore access to the database](../operations/sqlite.md#assistant-storage-failures)
and restart swarm-deploy to bring the assistant back.

## Model settings

Choose a model that supports tool calls. `apiTokenPath` must point to a non-empty token file.
Relative paths resolve from the configuration directory. `temperature` takes a string from
`"0"` to `"2"` and `maxTokens` takes a positive integer.

Leave `reasoningEffort` unset to use the provider default. For models that support it,
choose `none`, `minimal`, `low`, `medium`, `high`, `xhigh` or `max`.
Use `assistant.systemPrompt` for project-specific instructions.

## Tool access

**`tools: []` allows all registered tools**, including operations that require confirmation.
To limit the assistant to service lookup, health checks, tasks and logs, replace the value of
`assistant.tools` with this list.

```yaml
assistant:
  tools:
    - target_resolve
    - service_health_get
    - service_task_list
    - service_logs_get
```

Use exact [tool names](tools.md), including the underlying action name for changes.
Categories only work with `tool_load`. Loading a schema cannot expand the allowlist.
[Read-only chats](operations.md#read-only-chats) also block changes that the installation permits.

## Trace Explorer

To investigate requests, run [Trace Explorer](https://github.com/swarm-deploy/trace-explorer)
with its v1 gRPC API on the same trusted private network as swarm-deploy.
Add this top-level section to the assistant configuration and restart swarm-deploy.

```yaml
integrations:
  traceExplorer:
    endpoint: trace-explorer:9090
```

Use a host and numeric port (1–65535). Swarm service names with a stack prefix
such as `infra_trace-explorer:9090` work too. The connection uses plaintext gRPC.
Restrict network access to trusted clients because the server also offers raw
trace reads. The assistant uses only [bounded views](tools.md#reading-traces).
Its allowlist applies only to assistant tools. Recorded values, including SQL
and HTTP headers, can reach the model and persist in chat history.

Omit the endpoint or leave it empty to disable all four tools. A disabled
assistant opens no connection. If the service is unreachable, reads fail
within ten seconds and other tools remain available. Neither MCP nor
`system.tracing` is required. Export and sampling settings remain independent.

To verify connectivity, ask the assistant to list OTel services. With an explicit
allowlist, include the desired `trace_*` names individually. To investigate from logs,
also allow `service_logs_get` or `service_task_logs_get`.

## Service search and RAG

`target_resolve` checks the [service catalog](../services.md), GitOps stacks and open alerts
before falling back to ranked search. This helps identify a target even if a deployment
failed before the service reached the catalog. For current health, use [diagnostics](diagnostics.md).

- Leave `assistant.model.embeddingName` empty for lexical search without embedding requests.
- Set it to an embedding model supported by your provider to enable semantic search.
  This may incur additional costs for queries and changed catalog entries.

Startup reuses valid saved embeddings without calling the provider. Changing the embedding
model or endpoint invalidates the cache. Search falls back to lexical matching until catalog
updates refresh the index. Disabling embeddings preserves the saved vectors.

## Language and time

`system.language` sets the UI, reply and progress language to English (`en`, default) or
Russian (`ru`). It takes precedence over language instructions in `assistant.systemPrompt`.
Existing messages keep their original language.

Set `system.timezone` to an IANA name such as `Europe/Moscow` and restart swarm-deploy.
The default is `UTC`. The assistant receives the current UTC time and installation
timezone once per question, even when `date` is unavailable. It uses that same
reference throughout the reply. Specify a timezone in your question to override
the installation timezone for dates such as “today”. Allow `date` for fresh local
time, offset and weekday lookups.

Check [Pause Sync deadlines](operations.md#pause-sync) in the installation timezone.
The UI displays timestamps in the browser timezone.
