# AI Assistant

The optional assistant helps you investigate failed deployments, inspect Docker Swarm services
and prepare changes. Enable it with `assistant.enabled: true` and configure an
[OpenAI-compatible endpoint](assistant/configuration.md).

Try asking **“Why did the last deployment of prod/api fail?”** The assistant can link the alert
to a deployment attempt, inspect init job diagnostics and compare the rollout with current service health.

## Guides

| I want to… | Read |
| --- | --- |
| Configure a model, restrict tools or set the language and timezone | [Configuration](assistant/configuration.md) |
| Understand the model loop, history, safeguards and limits | [Request lifecycle](assistant/lifecycle.md) |
| Look up a tool name, category or required integration | [Tool reference](assistant/tools.md) |
| Check service health, resource usage, TLS, Git or running settings | [Diagnostics](assistant/diagnostics.md) |
| Investigate an incident and save a postmortem | [Incident investigations](assistant/incidents.md) |
| Restart or scale a service, control sync or propose Git changes | [Operations and confirmation](assistant/operations.md) |
| Understand service lookup, embeddings and cache refresh | [Service RAG index](assistant/rag.md) |
| Integrate a client, poll a chat or read token usage | [HTTP API](assistant/api.md) |

## How a request works

```mermaid
flowchart TD
    A["Check input and save the question"] --> B{"Handled locally?"}
    B -->|Yes| G["Save and return the reply"]
    B -->|No| C["Model receives context and allowed tools"]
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
