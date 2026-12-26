---
name: docs-sync
description: Audit or update swarm-deploy documentation against a change or topic. Use for documentation work, implementation with user or architecture impact, and PR reviews even when no Markdown changed.
---

# Documentation sync

## 1. Set the scope

- **Review or audit** is read-only. Report findings without editing files,
  creating branches or opening PRs.
- **Implementation or requested edits** update only affected material within
  the authorized scope. Report any gaps left by explicit exclusions.

For a PR, inspect the complete diff against its target. For local work, include
uncommitted changes. For a topic audit, start from the requested behavior and
pages. Expand to the whole repository only for a full audit.

## 2. Identify the readers

Check each question independently. A change can affect both audiences or neither.

1. What can users now do, configure or observe differently? Consider removed
   options, defaults, validation, UI actions, CLI/API results, permissions,
   events, notifications, failure handling and upgrade steps.
2. Which architectural decision, ownership boundary or invariant changed?
   Check existing contracts even when the external behavior is unchanged.

Skip documentation edits for routine refactors with unchanged contracts.
A fix that restores documented behavior may need no text change. Always
check explicitly requested pages and changes to documentation itself.

## 3. Check both directions

Read `.ai/rules/documentation.md` and the relevant audience rule for each
page under consideration, including missing pages. Use
`.ai/rules/product-documentation.md` for the README and product guides and
`.ai/rules/technical-documentation.md` for `docs/architecture/`.

- **Code to docs.** Find where the reader would look for each affected behavior.
  Search by current and previous names, follow links from the README and check
  related examples. A mention in release notes alone cannot teach a workflow.
- **Docs to code.** Check the affected claims and examples against the owning
  implementation and tests. Verify YAML keys and defaults in `internal/config/`,
  REST contracts in `api/`, and UI labels in `ui/src/i18n/`. Check removed
  behavior for stale instructions and links.

Use these starting points when relevant. A matching path alone never requires an edit.

| Change | Check |
| --- | --- |
| Service graph or export actions | `docs/services.md` and the graph view tests |
| Reconciliation or drift | `docs/reconciler.md`, `docs/drift.md` |
| Public event or notification payload | `docs/event-history.md`, `docs/notifications.md` |
| Assistant settings or tools | `docs/assistant/configuration.md`, `docs/assistant/tools.md` |
| Runtime YAML | Relevant guide, `testenv/` and `deploy-examples` per `AGENTS.md` |

## 4. Resolve and verify

In read-only mode, give the missing or incorrect claim, reader impact, source
file and symbol or test, and the smallest correction at a named page and section.
In a PR review use the existing Findings format and limit findings to the diff.

When editing, correct the existing explanation first. Add a page only for a
distinct reader task or architectural decision that lacks a suitable home.
For runtime configuration changes follow the companion PR requirements in
`AGENTS.md`. Check changed links and anchors, validate complete examples
(e.g. `sd lint <configPath>` for a runnable swarm-deploy configuration), and
reread the diff for duplication and lost caveats. Report specific unverified
claims or checks that could not run.
