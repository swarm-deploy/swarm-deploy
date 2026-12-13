# Request lifecycle

[AI Assistant](../assistant.md)

The [chat service](../../internal/modules/assistant/application/chat/service.go) owns each request.
The [engine](../../internal/modules/assistant/application/engine/engine.go) runs a single model loop
with local Go tools. There is no separate model call to route a question.

## From message to reply

1. **Accept the request.** The client [starts or polls a request](api.md) on the same endpoint.
   When starting, the service checks the message, loads recent history and saves the question before
   calling the model. If the write fails, generation never starts.
2. **Check for a local reply.** An active [operation](operations.md) gets the first chance to
   handle the message. Exact greetings and acknowledgements such as “hi” or “спасибо” then
   receive a local reply. Other messages enter the model loop.
3. **Build context.** The engine combines the [system prompt](../../internal/modules/assistant/application/engine/prompts/base.md),
   installation language, access rules, project instructions, recent messages and available tools.
   The model can ask for more data or answer immediately.
4. **Handle tool calls.** The engine checks access and processes calls within a batch sequentially.
   It checks results for injection before another model step. Ordinary results and errors stay in
   the current request so the model can follow references or recover from a failed lookup.
5. **Finish.** The model can return text, or the backend can produce a final reply directly,
   for example a confirmation prompt. For journal and timeline queries the engine can append
   source coverage to the answer. It saves the reply before activating a pending operation.
   [Postmortem generation](incidents.md#postmortem-generation) saves its own reply with the artifact.

## Loading tools

The first model request includes allowed [core tools](tools.md#core-tools), previously loaded
schemas for the same chat and a short catalog of allowed [extended tools](tools.md#extended-tools).
For example, the model can call `tool_load` with these arguments to request the resource
diagnostics and a Git history lookup in one step.

```json
{"names":["resources","git_commit_list"]}
```

The next model request includes the full JSON schemas. Loading does not run the tools.
The [loader](../../internal/modules/assistant/application/engine/tool_load.go) accepts
1–12 tool or category names per call. Failed attempts count toward the limit.

## Limits

| Scope | Limit |
| --- | --- |
| Active requests | One per chat and up to eight per process |
| Execution timeout | 2 minutes, independent of the client's long-poll timeout |
| Message | 16 KiB after trimming |
| Tool execution | 8 rounds per user message. A batch of independent calls takes one round. |
| Schema loading | 3 calls per message. A batch containing only loads within this budget uses no execution round. |
| Model history | 8 previous messages across both roles. Each previous assistant reply is limited to 1,400 characters. |
| Reference IDs | Up to 8 each for service targets, deployment IDs and alert IDs from recent tool evidence |
| In-memory history | 24 messages per chat |

A repeated batch stops further execution. The engine compares names and canonical JSON arguments
regardless of call order, taking unloaded schemas into account. A lookup attempted before loading
can run once its schema is available. If a batch repeats or the eighth round finishes without
a terminal result, the model gets one final request without tools. Further calls are ignored.

These limits do not cap total input tokens. Results collected during this request travel with
subsequent model calls. Lookups with different IDs count as different calls.

## History and restarts

SQLite stores chats and messages in `assistant_chats` and `assistant_turns` in
`<dataDir>/swarm-deploy.sqlite`. A saved question remains visible if generation or reply
persistence fails. The UI marks it unanswered. An unsaved reply stays out of future context.

The setting `assistant.conversation.storage.inMemory.ttl` defaults to one hour. It controls
the conversation cache, loaded tool names and pending operations, each with its own expiry.
After expiry or restart, the service can restore recent messages from SQLite. Active requests,
loaded schemas and pending confirmations live only in memory. An old confirmation prompt
in history cannot authorize a change.

## Prompt injection protection

The built-in prompt treats log lines, alerts, Git metadata and other external content as
untrusted data. The [input and result checks](../../internal/modules/assistant/application/guard/injection.go)
and the model's reporting tool have different effects.

| Detection path | Chat result |
| --- | --- |
| Input matches a guard pattern | `rejected` before the question is saved |
| Tool output matches a guard pattern | `rejected` after the question was saved |
| Model successfully calls `assistant_prompt_injection_report` | `completed` with a refusal. The engine suppresses the other calls in that batch. |

The reporting tool publishes an `AssistantPromptInjectionDetected` event. The engine permits
one reporting attempt per request. See [API outcomes](api.md#interpret-the-response) for
read-only refusals and other completed replies.

## Tracing

The assistant run span records request-size diagnostics without recording prompt or user content: `swarm-deploy.assistant.request.system_prompt_chars`, `swarm-deploy.assistant.request.history_chars`, `swarm-deploy.assistant.request.context_chars`, `swarm-deploy.assistant.request.user_message_chars`, `swarm-deploy.assistant.request.tools_chars`, `swarm-deploy.assistant.request.message_count`, and `swarm-deploy.assistant.request.tool_count`. For a completed terminal action, it also records `swarm-deploy.assistant.terminal_tool`. Tool execution spans use the OpenTelemetry GenAI attribute `gen_ai.operation.name=execute_tool`. Log and raw dossier tool results are excluded from tool span attributes. Only their encoded character count is recorded.

See [tracing](../tracing.md) and [token usage](api.md#token-usage).
