---
name: product-documentation
description: Guides for swarm-deploy users, operators and API consumers
apply: by file patterns
globs: ["README.md", "docs/**", "!docs/architecture/**"]
---

# Product documentation

Help the reader make a decision, perform a task or diagnose an outcome.
Keep the README focused on what swarm-deploy does, first deployment and
links to the relevant guides.

Choose the structure that fits the question. Use only what the reader needs.

- For a procedure, state prerequisites, show the action and explain how to
  verify the result. Call out destructive effects before the step.
- For a setting, give its exact key, accepted values, default or omission
  behavior and any restart or compatibility implications that affect use.
- For troubleshooting, start with an observable symptom, then show how to
  distinguish causes and recover safely.

Explain implementation details only when they change what the reader must do
or expect. Keep Go types, SQL column names, migration IDs and internal call
sequences out of ordinary usage instructions.

For example, “Changing only release metadata does not start a deployment”
answers an operator's question. Listing the Go types involved in calculating
the digest adds nothing to that answer.
