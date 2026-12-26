# AI Assistant

The optional assistant helps you investigate failed deployments, inspect Docker Swarm services
and prepare changes. Enable it with `assistant.enabled: true` and configure an
[OpenAI-compatible endpoint](assistant/configuration.md).

Try asking **“Why did the last deployment of prod/api fail?”** The assistant can link the alert
to a deployment attempt, inspect init job diagnostics and compare the rollout with current service health.

## Attach a resource to a message

On a service page, the message field shows a chip such as **wheremy-beer / web-gateway**.
You can ask **“Why is it restarting?”** and the assistant can use that exact service.
Other supported pages and open alert or deployment details can also supply a reference.

Select the chip’s **×** to leave that reference out of new messages. It stays removed while
you are on the same object, even if you switch chats or close and reopen the assistant.
Opening another object and then returning makes the original chip available again. Each
sent message keeps its own references, which remain visible when you reopen the chat.

## Guides

- [Configuration](assistant/configuration.md) — model settings, service search, tool access and language.
- [Request lifecycle](assistant/lifecycle.md) — track progress, [stop a reply](assistant/lifecycle.md#stop-a-reply) or download a chat.
- [Tool reference](assistant/tools.md) — tool names, categories and required integrations.
- [Diagnostics and incidents](assistant/diagnostics.md) — outages, resource usage and postmortems.
- [Operations and confirmation](assistant/operations.md) — restarts, scaling, sync control and Git proposals.
- [OpenAPI specification](../api/assistant.yaml) — request and response formats.

## How a request works

```mermaid
flowchart TD
    A["Check input and save the message"] --> B{"Reply to a pending operation?"}
    B -->|Yes| P["Process confirmation, cancellation or missing input"]
    P --> G["Save and return the reply"]
    B -->|No| H{"Known greeting or thanks?"}
    H -->|Yes| T["Use a predefined reply"]
    T --> G
    H -->|No| C["Model receives context and allowed tools"]
    C --> D{"Model response"}
    D -->|Answer| G
    D -->|Tool calls| E["Check access, run tools and check results"]
    E -->|More evidence needed| C
    E -->|Terminal result or confirmation prompt| G
    E -->|Round limit or repeated batch| F["Final answer without tools"]
    F --> G
```

- **Evidence.** The catalog helps identify a service. Tools read deployment history, live Swarm state
  and optional Node Journal data. Missing observations can leave a diagnosis incomplete.
- **Tool selection.** One model loop chooses the next step. Core tools are available immediately.
  The model can load additional schemas with `tool_load`.
- **Changes.** The backend validates the target and requires explicit confirmation before changing
  Swarm or GitOps state. Read-only chats block these operations.
