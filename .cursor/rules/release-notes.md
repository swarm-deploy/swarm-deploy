---
name: release-notes
description: Standard format and writing rules for release notes
apply: by file patterns
globs: ["**/*release-notes*.md"]
---

# Release notes

Use this format for every release, including patch releases. Write in English.

## Structure

Use the following sections in this exact order:

1. **Summary** — a short introductory paragraph without a heading, describing the main purpose of the release. Required.
2. **Features** — new capabilities.
3. **Improvements** — improvements to existing behavior, performance, reliability, or UX.
4. **Bug fixes** — corrections to incorrect behavior.
5. **Breaking changes** — incompatible changes and their impact.
6. **Upgrade notes** — migration steps, configuration changes, new requirements, and compatibility considerations when relevant.
7. **Internal changes** — significant architectural changes and refactoring worth communicating.
8. **Full changelog** — a link to the comparison with the previous release. Required; for the first release, link to the released tag's commit history instead.

Omit empty optional sections. Do not add module-specific sections, a separate `Highlights` section, or an `Included changes` section. The release title belongs to GitHub's release title field, not the body.

## Template

```markdown
<Short release summary.>

## Features

- <Feature description> (#PR)

## Improvements

- <Improvement description> (#PR)

## Bug fixes

- <Fix description> (#PR)

## Breaking changes

- <Breaking change and its impact> (#PR)

## Upgrade notes

- <Required action or compatibility requirement>

## Internal changes

- <Significant internal change> (#PR)

**Full changelog:** [<previous tag>...<new tag>](<repository comparison URL>)
```

The placeholders and optional sections are illustrative; do not include them verbatim in the finished notes.

## Writing and verification

- Review the actual changes between the previous release tag and the intended release commit or tag. Use merged PR descriptions as supporting evidence, not as a substitute for reviewing the diff.
- Verify the release range, PR references, configuration defaults, migrations, and compatibility requirements before reporting them. Do not invent unavailable references or claim unverified behavior.
- Describe observable user or operator impact rather than implementation details. Keep each bullet concise and group related changes into a single entry where practical.
- Reference the relevant PR next to each change when available, using a GitHub PR link or `#NNN` in the same repository.
- Do not duplicate the same change across sections. Upgrade notes may explain actions required by a previously described change without repeating its description.
- Keep configuration and dependency compatibility information in `Upgrade notes`. Include exact setting names, defaults, and required actions when relevant.
- Do not list every commit, routine dependency bump, test change, or minor internal refactoring. Include significant internal changes only.
- Keep the summary proportional to the release size. A small patch release does not need extensive explanations.
- Describe user-visible event changes in the appropriate change category. The mandatory `Events` section for pull request descriptions does not apply to release notes.
