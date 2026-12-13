# Assistant HTTP API

[AI Assistant](../assistant.md)

See the [OpenAPI contract](../../api/assistant.yaml) for schemas and parameters.

| Method and path | Purpose |
| --- | --- |
| `POST /api/v1/assistant/chat` | Start a request or poll an existing one |
| `GET /api/assistant/suggestions` | Get localized suggestions for an empty chat |
| `GET /api/v1/assistant/chats` | List chat summaries by latest activity |
| `GET /api/v1/assistant/chats/{conversationID}` | Read messages, usage and any active request |
| `PUT /api/v1/assistant/chats/{conversationID}/title` | Rename a chat without changing its activity time |
| `PUT /api/v1/assistant/chats/{conversationID}/read` | Mark the viewed reply as read using its `sequence` |
| `POST /api/v1/assistant/chats/{conversationID}/postmortem` | Generate or update a postmortem from an investigated chat |
| `GET /api/v1/assistant/artifacts` | Page through stored artifacts using `cursor` and `limit` |
| `GET /api/v1/assistant/postmortems` | Search summaries by query, stack, service or time range |
| `GET /api/v1/assistant/postmortems/{postmortemID}` | Read the full document and Markdown |
| `GET /api/v1/assistant/usage` | Read token totals by chat creation date |

## Start a request

Send a message to `POST /api/v1/assistant/chat`. Omit `conversation_id` to start a new chat.
To continue an existing one, send its ID with the next message.

```json
{
  "message": "Why did the last deployment of prod/api fail?",
  "title": "Investigate prod/api",
  "read_only": true,
  "wait_timeout_ms": 12000
}
```

The initial `title` is optional and accepts up to 60 Unicode code points after trimming.
An empty title defaults to the first message. Set `read_only` at creation time.
The stored mode applies to subsequent messages. Each chat accepts one active request.

## Poll a request

The default wait is 12 seconds and the maximum is 30 seconds. When the wait expires,
the request can continue in the background. An in-progress response can look like this.

```json
{
  "status": "in_progress",
  "conversation_id": "chat-1",
  "request_id": "request-1",
  "read_only": true,
  "activity": ["Analyzing request", "Generating response"],
  "poll_after_ms": 1000
}
```

After `poll_after_ms`, send the returned IDs to the same endpoint without `message`.
Repeat while the status is `in_progress`.

```json
{
  "conversation_id": "chat-1",
  "request_id": "request-1",
  "wait_timeout_ms": 12000
}
```

After a page reload or connection failure, fetch the chat and resume polling with
`active_request.request_id` if present. A process restart ends active requests.
See [history and restarts](lifecycle.md#history-and-restarts).

## Interpret the response

`completed` means the assistant produced a reply. Check the reply and any structured outcome
before treating an operation as successful. For example, asking to restart a service in a
read-only chat can return the following response.

```json
{
  "status": "completed",
  "conversation_id": "chat-1",
  "request_id": "request-2",
  "read_only": true,
  "outcome": "operation_blocked",
  "restriction": "read_only",
  "operation": "service_restart_trigger",
  "answer": "This read-only chat cannot perform operations that change runtime or GitOps state."
}
```

- `answer_sequence` identifies a persisted reply. Use this value as `sequence` when marking a chat read.
- `selection` provides choices for clarification or [confirmation](operations.md). Send the selected value as a new message.
- `artifacts` can include Git branches, pull requests or a [postmortem](incidents.md#postmortem-generation).
- `activity` contains localized progress such as tool names and durations. Chat responses and
  history omit raw tool calls, arguments, results and model reasoning. Saved activity can be
  shown again when reopening the chat and stays out of model context.
- `failed` indicates a request failure. Check `error_message`. A [guard rejection](lifecycle.md#prompt-injection-protection)
  returns `rejected`. A disabled assistant returns `disabled`.

## Empty-chat suggestions

The suggestions endpoint returns a `suggestions` array with `id`, `title`, and `prompt` for each item. The drawer displays the localized title and sends the full prompt. The endpoint lists the most recently changed deployed service and the newest alert when available, followed by cluster state and today's deployments. If either dynamic source fails, the other suggestions are still returned with HTTP 200.

Alert suggestions use the alert kind and selected metadata, including the alert ID, status, and creation time in UTC. They omit the original alert title and message and ask the assistant to verify the cause against deployment and cluster data.

## Token usage

`GET /api/v1/assistant/usage?from=2026-11-01&to=2026-12-01&interval=weekly`

The Usage screen groups each chat's accumulated token totals by its UTC creation date. It includes chats created before the Usage feature was introduced. Further activity in an existing chat increases the totals in its original bucket.

The usage endpoint takes required UTC dates in `YYYY-MM-DD` format and an `interval` of `daily`, `weekly`, or `monthly`. The range includes `from` and excludes `to`. Weeks start on Monday and months on the first. Each bucket counts chats created within the requested range.

The response contains ascending `buckets` with `start`, `input_tokens`, `output_tokens`, and provider-reported `total_tokens`. Empty intervals between populated buckets are returned as zeros. A range without chats with token totals returns an empty array.
