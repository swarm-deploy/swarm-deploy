---
name: testing
description: Choosing, writing and reviewing tests across the project
apply: always
---

# Testing

## Choose the regression

- Name the failure and its impact. Prioritize data loss, unauthorized operations, duplicate side effects, races, broken compatibility and misleading diagnostics.
- Exercise the real entry point at the cheapest layer that owns the behavior. Extend an existing case when possible. Add another layer only for a distinct failure at that boundary.
- For a bug fix, show that the case fails before the fix and passes afterwards when reproducible. If existing coverage is sufficient, run it and describe what you verified.

## Check the outcome

- Assert observable results, persisted state, specific errors or external effects. Use independent expectations. Never compute the answer with the implementation under test or duplicate its algorithm.
- Mock only necessary boundaries. A mock call matters when it represents a contract, such as preventing an unconfirmed write, a second Init Job or a Docker call in catalog mode.
- Scripted LLM replies can exercise orchestration, context propagation and tool restrictions. Evaluate model judgment and tool choice with real models in `testenv/experiment`.
- Avoid assertions on private state, source text, prompt wording, internal call order or library behavior. Enforce import boundaries with static analysis. Pin defaults, schemas and limits only where compatibility or an operational guarantee depends on them.
- Keep unit tests deterministic. Control time and external dependencies. Reserve live services for explicit integration or end-to-end scenarios.

## Protect performance

- State which operation is bounded and why. Count actual reads, writes or requests at the I/O boundary against an independent budget. For scaling risks, compare representative small and large inputs.
- Use benchmarks for elapsed time. Keep latency thresholds out of unit tests.
