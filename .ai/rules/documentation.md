---
name: documentation
description: Shared writing and verification rules for product and architecture documentation
apply: by file patterns
globs: ["README.md", "docs/**"]
---

# Documentation

Start with the reader's question. Read the surrounding section before deciding
whether to correct a sentence, replace an example, remove text or add a page.

- Give each explanation one home. Link to it where another task needs context.
  If both audiences need a topic, explain the operational effect in the guide
  and the invariant that preserves it in the architecture notes.
- Describe current behavior. Keep the sequence of PRs, design proposals and
  release announcements out of guides. Preserve upgrade steps that readers still need.
- Use the product's terms and exact identifiers. Prefer a concrete action and
  result over marketing claims, invented terms or phrases like “provides support for”.
- Verify claims against implementation, tests and public contracts. If sources
  disagree, identify the specific discrepancy before presenting it as fact.
- Replace stale advice in place. Delete repetition and irrelevant implementation
  details in the affected passage. Preserve limitations, failure cases and warnings.
- Keep examples small. Mark partial snippets clearly, use placeholders for
  credentials and check complete examples with the appropriate validator.
