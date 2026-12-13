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

## Model settings

- Set `assistant.model.name` to a model that supports tool calls at your configured endpoint.
- `apiTokenPath` must point to a non-empty token file. Relative paths resolve from the configuration directory.
- `temperature` is a string representing a number from 0 to 2. The default is `"0.2"`.
- `maxTokens` is a positive integer. The default is `800`. [Postmortems](incidents.md#postmortem-generation)
  have a separate minimum output budget.
- `reasoningEffort` accepts `none`, `minimal`, `low`, `medium`, `high`, `xhigh` or `max`.
  Choose a value supported by your provider and model. Omit it to leave `reasoning_effort` out of the request.
- `assistant.model.embeddingName` is optional. Leave it empty for lexical lookup without embedding requests.
  See [Service RAG index](rag.md) for semantic search.
- `assistant.systemPrompt` appends project-specific instructions to the built-in prompt.

## Tool access

**An empty `assistant.tools` list allows every registered tool**, including operations that require
confirmation. To restrict access, list exact [tool names](tools.md). For example, this fragment
allows service lookup and health checks without enabling runtime changes.

```yaml
assistant:
  tools:
    - target_resolve
    - service_health_get
    - service_task_list
    - service_logs_get
```

The engine filters core schemas, the extended catalog, schema loading and execution.
Category names are for `tool_load` only. Loading a schema cannot grant access to a disallowed tool.
The security reporting tool is always available. To allow an operation, list its underlying name,
such as `service_restart_trigger`. The engine supplies the appropriate [confirmation controls](operations.md).

A client can also set `read_only: true` when [creating a chat](api.md#start-a-request).
This blocks Swarm and GitOps changes for that chat even if the global list permits them.

## Language

`system.language` selects English (`en`, the default) or Russian (`ru`) for the assistant UI, new replies, and execution progress. The assistant uses the installation language even when the question or earlier messages are in another language. Changing the installation language applies to the next reply in an existing chat. Saved messages and their activity remain in their original form. The installation language takes precedence over language instructions in `assistant.systemPrompt`.

Both `yes` / `no` and `да` / `нет` work for operation confirmations. Resource names, identifiers, commands, and quoted tool output keep their original spelling.

## Calendar timezone

`system.timezone` configures the installation-wide calendar timezone as an IANA name such as `Europe/Moscow`, `Europe/Amsterdam`, or `Asia/Yekaterinburg`. The default is `UTC`. `Local` is not supported because it depends on the container environment. Restart swarm-deploy after changing this setting.

The `date` tool uses `system.timezone` unless the user asks for a different IANA timezone.
Its schema asks the model to look up the time before interpreting relative dates such as
“yesterday” or “this morning”. Include `date` in an explicit allowlist to enable that lookup.
The assistant displays [Pause Sync deadlines](operations.md#pause-sync) in the installation timezone.
Stored timestamps remain in UTC. The UI displays dates in the browser timezone.
