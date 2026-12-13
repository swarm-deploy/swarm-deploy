# AI Assistant

The optional assistant helps you investigate failed deployments, inspect Docker Swarm services
and prepare changes. Enable it with `assistant.enabled: true` and configure an
[OpenAI-compatible endpoint](assistant/configuration.md).

Try asking **“Why did the last deployment of prod/api fail?”** The assistant can link the alert
to a deployment attempt, inspect init job diagnostics and compare the rollout with current service health.

## Guides

| I want to… | Read |
| --- | --- |
| Configure the model, service search, tool access and language | [Configuration](assistant/configuration.md) |
| Understand the model loop, history, safeguards and limits | [Request lifecycle](assistant/lifecycle.md) |
| Look up a tool name, category or required integration | [Tool reference](assistant/tools.md) |
| Diagnose an outage, check resource usage or save a postmortem | [Diagnostics and incidents](assistant/diagnostics.md) |
| Restart or scale a service, control sync or propose Git changes | [Operations and confirmation](assistant/operations.md) |
| Look up request and response formats | [OpenAPI specification](../api/assistant.yaml) |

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
