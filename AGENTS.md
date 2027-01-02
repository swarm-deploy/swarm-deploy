## Project Context
- Name of project = Swarm Deploy
- This project implements Continuous Deployment for Docker Swarm

## Projects Rules
- Before modifying code, read `.ai/rules/architecture.md` in full and identify the modules and supporting boundaries affected by the task. This rule applies to every coding task, regardless of file type.
- Before starting any coding task, inspect `.ai/rules/*.md` frontmatter and load and follow only the rules applicable to the files being changed.
- Treat frontmatter as policy:
- `apply: always` means rule is always active.
- `apply: by file patterns` + `globs` means apply only to matching files. A pattern starting with `!` excludes those paths from that rule.
- `alwaysApply: true` means apply regardless of globs.
- In the first progress update, briefly state which `.ai` rules were loaded.
- For Pull Request reviews, use the `.ai/skills/pr-review/SKILL.md` skill.
- For Go changes, run `make check` before finishing. For UI changes, run `npm test` and `npm run build` in `ui/`. If a check cannot run, report why.
- If instructed to create a pull request, always assign appropriate repository labels to the PR before finishing the task. Use only the allowed labels from the file `.github/workflows/pr-labels.yaml`
- When changing runtime configuration fields, defaults, validation, or supported YAML shapes, update the affected files in `testenv/` and the examples in `https://github.com/swarm-deploy/deploy-examples` in the same task. Open a companion PR in `deploy-examples` and link it from the main repository PR. The main repository's `testenv/` remains the executable compatibility fixture; do not copy deployment examples back into this repository.

## Documentation

- Use `.ai/skills/docs-sync/SKILL.md` for documentation tasks and before finishing changes to user-visible behavior or architectural contracts, even if the diff contains no Markdown. Check both kinds of impact independently.
- For audits and PR reviews, use read-only mode. For implementation, update affected pages within the requested scope. Respect explicit limits on documentation edits.
- Keep product guidance in `README.md` and `docs/`. Reserve `docs/architecture/` for maintainers. Apply the shared documentation rule and the rule for the intended audience to each page.

## Pull Request Descriptions

- Every pull request description MUST include `## User-facing changes` and `## Events`, including PRs that only change backend or internal code.
- Under `User-facing changes`, describe changes to observable user behavior: UI/UX, sync and deployment behavior, statuses, diagnostics, errors, notifications, and assistant responses. Describe the effect on users, not just implementation details. Write `None` if there is no user-facing impact.
- Under `Events`, list added, changed, or removed domain, lifecycle, and activity events, including their name/type, emission conditions, payload or meaning, and where users see them when applicable. Include changes to event consumption or presentation that affect behavior. Write `None` if events are unchanged.
- Review the actual diff before claiming `None`. Keep these sections accurate when a PR changes during review.

## Conventional Commits

- Commit messages and PR titles MUST follow Conventional Commits.
- Format: `<type>[(scope)]: <description>`.
- Use lowercase types and concise English imperative descriptions.
- Examples: `feat: add notifications`, `fix: correct tracing keys`, `docs: update architecture`.

## Release Notes

- Before preparing or updating release notes, read and follow `.ai/rules/release-notes.md`, even when the notes are produced outside the repository.
- Release notes and pull request descriptions have separate formats.

## Maintainer Approval and Architecture Decisions

**Agents MUST resolve ambiguities with the maintainer before implementation and MUST NOT make architectural decisions without explicit maintainer approval.**

- Before implementing, identify unclear or conflicting requirements, scope, expected behavior, acceptance criteria, and implementation constraints.
- For each ambiguity, propose concrete, actionable solutions with their pros, cons, and trade-offs. Recommend a preferred option with rationale and request an explicit maintainer decision. If only one viable solution exists, explain why.
- Do not guess, silently choose an interpretation, or expand scope. If an ambiguity emerges during implementation, pause the affected work until it is resolved.
- Preserve documented architectural boundaries and contracts, but do not treat existing implementations or patterns as inherently correct.
- Do not introduce additional implementation requirements based on problems, risks, assumptions, or future scenarios identified by the agent without explicit maintainer approval.
- Report such findings separately, explain their applicability and consequences, and propose solutions for consideration. Establishing that a problem exists does not authorize solving it.
- Identify the root cause before choosing a solution.
- Prefer fixing problems at the layer responsible for them rather than introducing workarounds, duplicated logic, or special cases.
- Do not preserve flawed implementations merely to minimize the diff or avoid refactoring. Keep the scope focused on the task, not the number of changed lines.
- If the proper solution requires an architectural change, explain the alternatives and trade-offs and obtain explicit maintainer approval before implementation. Do not substitute a workaround solely to avoid seeking approval.
- Respect the responsibilities and dependency directions documented in `.ai/rules/architecture.md`; reuse existing components, interfaces, and interaction patterns before introducing abstractions.
- Do not introduce cross-module dependencies, transfer responsibilities, or change architectural contracts without explicit maintainer approval.
- If an implementation conflicts with an established boundary, stop the conflicting work, explain the conflict, motivation, alternatives, and trade-offs, recommend a solution, and request explicit maintainer approval before proceeding. Do not resolve documented architectural ambiguities by inventing a rule.
- Approval of a task does not imply approval of architectural changes.
- Routine local refactoring and implementation decisions are allowed without separate approval when they are unambiguous and preserve established behavior, architectural responsibilities, and boundaries.

**When in doubt, propose options and ask before implementing.**

The module inventory, ownership, interactions, and known boundary issues are in
`.ai/rules/architecture.md`. Existing scoped instructions supplement these rules.

## Assistant Tools

Built-in assistant tools are implemented in Go under
`./internal/modules/assistant/tools/`.

Tool names generally follow `{module}_{entity}_{action}`.
For example, the tool for listing Docker networks is `docker_network_list`.
Consult the existing tool definitions and registration for actual names.

