---
name: technical-documentation
description: Architectural decisions and contracts for maintainers
apply: by file patterns
globs: ["docs/architecture/**"]
---

# Technical documentation

Write for someone changing the system. Explain a constraint they could
accidentally break, why it exists and what would fail if it changed.

- Document durable decisions, ownership, interactions and invariants that
  span components or are hard to infer from a local reading of the code.
  Include transaction, ordering, recovery or compatibility details where relevant.
- Point to the owning code and tests. Keep the module inventory and agent
  constraints in `.ai/rules/architecture.md`. Link to operator procedures.
- Omit file-by-file tours, mechanical refactors and details obvious from the
  implementation. Removing an internal detail from a guide does not by itself
  justify creating an architecture page.

For example, explain why a deployment outcome and its completion event
must commit together and what a crash between separate commits would lose.
A list of repository methods does not explain that guarantee.
