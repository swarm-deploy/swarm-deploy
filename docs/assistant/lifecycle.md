# Request lifecycle

[AI Assistant](../assistant.md)

## From message to reply

The REST API accepts request bodies up to 1 MiB, including JSON escaping and
whitespace. Chat requests also have a 64 KiB limit on the combined decoded
message, title, conversation and request IDs, and serialized context.
Exceeding either limit returns HTTP 413 with `error_code: request_too_large`.

The assistant saves the question before calling the model. If the write fails, generation
never starts. Before starting the main model loop, the assistant checks two cases in order.

- **Pending [operation](operations.md).** The backend handles confirmation, cancellation
  and missing input. If a service name has no catalog match, it can ask the model to suggest
  a target from the catalog. If several services match, the user chooses one.
- **Greeting or thanks.** An exact match such as “hi” or “спасибо” gets a predefined
  reply without a model call.

Other messages enter a single model loop without a separate routing call.

1. The model receives the question, instructions, recent messages and permitted tools.
2. It can answer, request more tool schemas or call tools. The backend checks access and
   runs calls in a batch sequentially. Results and recoverable errors inform the next step.
3. The loop ends with an answer or a backend-generated reply, such as a confirmation prompt.
   For [incident investigations](diagnostics.md), the backend can add a note about missing
   or incomplete journal, timeline and [trace data](tools.md#reading-traces).

## Loading tools

[Core tools](tools.md#core-tools) have schemas available immediately. The model sees a compact
catalog of [extended tools](tools.md#extended-tools). Calling `tool_load` with a tool name or
category attaches permitted schemas on the next step. Loading alone runs no diagnostic checks.
Previously loaded schemas can be reused in the same chat.

One message allows up to **eight execution rounds** and **three schema loads**.
Several independent checks can share one round. A batch containing only schema loads within
the limit costs no execution round. A repeated batch or an exhausted execution budget
triggers one final model request without tools.

The model sees each fresh service or task log result in full once. If it requests another
tool, earlier log results larger than 512 bytes are reduced to at most 512 bytes each. The
compact copy keeps the count, a priority example when available and the service cursor.
This applies to both raw and grouped logs, including before a final answer without tools.
The original results remain available for postmortems. Other tools still accumulate during
the request, so the round limit does not cap total input tokens.

Across user messages the model sees up to eight previous messages from both roles, with
shortened replies and observed platform IDs. The summary distinguishes candidate
trace IDs from inspected traces and their selected span IDs. Full trace calls
and results remain in storage. The model can use the IDs to fetch details again
without replaying log and trace bodies in each follow-up.

## Waiting for a reply

A chat accepts one request at a time. The client uses long polling. If a poll times out,
the request can still be running. Reopen the chat to resume polling after a disconnect.

The chat API v1 returns structured `activity` in poll responses, active requests,
and saved messages. Each snapshot is ordered by invocation start and replaces
the preceding snapshot, including an empty list. Each item includes a stable
reply-scoped ID, the technical tool name, a title in the installation language,
the JSON argument object, and a status of `in_progress`, `completed`, `failed`,
or `cancelled`. Finished invocations include rounded `duration_ms` when
timestamps are available, including zero for calls under half a millisecond. Active requests
can also report a localized generation stage in `progress`.

This changes `activity` from an array of strings to an array of objects. Update
running Telegram bot instances to a build containing
[assistant-telegram-bot#22](https://github.com/swarm-deploy/assistant-telegram-bot/pull/22)
or an equivalent decoder change before rolling out the backend.
The assistant has a separate two-minute execution timeout.

A completed reply can be a refusal, a clarification or a report of a failed action.
Check the [operation outcome](operations.md) before assuming a change took effect.

## Stop a reply

Select **Stop generating** while the button is available. The chat shows
**Generation stopped** once cancellation finishes. The saved question stays
in history without an assistant reply. Stopping generation cannot interrupt
a confirmed operation that has started executing.

API clients can stop a reply when `cancellable` is `true`. Send
`POST /api/v1/assistant/chats/{conversationID}/cancel` with the active
`request_id` in the JSON body. HTTP 204 acknowledges the request. Continue
polling until the reply reaches a final status, such as `cancelled`. HTTP 409
means it has finished or can no longer be stopped. HTTP 404 means the
request ID did not match a request in that chat.

## History and restarts

SQLite preserves messages, including unanswered questions. Restarting the process loses
active requests, pending confirmations and loaded schemas. The next message can use saved
history, but an old confirmation prompt cannot authorize a change.

`assistant.conversation.storage.inMemory.ttl` defaults to one hour. It governs cached history,
loaded schemas and pending operations independently. It does not delete saved chats.

The Usage view groups tokens by the UTC date when the chat was created. Continuing an older
chat adds tokens to its original bucket.

## Downloading a chat

In chat history, press and hold the conversation on a phone or open **…**
next to it on desktop. Select **Download Markdown**.
The file includes saved messages, token totals when available, visible activity, reply
options and artifact links. It marks a reply that is still in progress. Downloading preserves
the read status and does not call the model. Internal tool arguments and results are excluded.

Set `web.origin` for absolute links back to Swarm Deploy. Without it, links use the
configured `web.basePath` and remain relative to the installation.

## Prompt injection protection

Logs, events, Git messages and release notes are untrusted data. The assistant is instructed
to ignore commands embedded in them. A guard can reject the question before it is saved or
reject a tool result after the question was saved. Both cases return `rejected`.
If the model reports an injection through its security tool, the chat can complete with a refusal.
