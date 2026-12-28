---
name: ui
description: Rules for swarm-deploy frontend changes
globs: ["ui/**/*.vue", "ui/**/*.ts", "ui/**/*.css", "ui/styles.css"]
apply: by file patterns
---

# Reuse first

- Check `@swarm-deploy/uikit/source` and `ui/src/components/` before creating a component. Prefer the kit on migrated screens and keep direct PrimeVue imports inside the kit.
- Use `AppCard`, `AppPanel`, and `AppStatusBadge` for their established presentation patterns. Keep using `AppTable`, `AppTableEmpty`, and `AppPagination`; do not introduce parallel implementations.
- Add a common component only for clear duplication with at least two meaningful usages. Prefer slots and composition over large prop-driven APIs.
- Never duplicate an existing UI pattern without a clear reason.

# Visual and operational consistency

- Reuse the existing CSS variables, typography, spacing, borders, radii, status colors, table styles, and interaction states. Preserve established responsive behavior.
- This is an infrastructure management UI, not a marketing site. Avoid decorative gradients, unnecessary shadows or animation, oversized spacing, excessively rounded cards, decorative icons, nested cards, and unjustified table-to-card conversions.
- Apply these rules to new and changed UI; they do not require removing established visual elements from unrelated pages.
- Keep structured data compact and scannable. Make resource names, image references, IDs, statuses, and error messages accessible; do not hide diagnostic information for visual simplicity.
- Emphasize resource identity, operational state, errors, navigation, and predictable controls. Do not visually promote secondary information.

# Responsive tables

- Every new or structurally changed table must adapt to narrow widths. Setting `min-width` and `overflow-x: auto` alone is insufficient.
- Keep the resource name or ID, operational status and primary actions visible without horizontal scrolling. Preserve access to secondary information, sorting, filters and row actions.
- Keep the table structure on mobile. Prefer compact multi-line rows and grouped columns. See [NetworksView](../../ui/src/views/NetworksView.vue) for grouped fields and [SecretsView](../../ui/src/views/SecretsView.vue) for mobile sorting.
- Prefer container queries when a sidebar, drawer or split view can constrain the table independently of the viewport. See [NetworkView](../../ui/src/views/NetworkView.vue).
- Accommodate long resource names, IDs, image references, filesystem paths and translated labels without losing access to the full values.
- Allow horizontal scrolling only where the data requires it. Explain why in the PR description.

# Component responsibilities

- Common components own reusable presentation and interaction behavior.
- Domain components retain business logic, API calls, status interpretation, resource formatting, and domain actions. Map domain states to common presentation variants.
- Pass simple presentation props or slots to common components instead of entire domain models.

# Localization

- Put all user-facing UI text in the i18n catalogs; do not hardcode labels, messages, placeholders, tooltips, or accessibility text in Vue and TypeScript files.
- Add or update the same translation key in both `ui/src/i18n/en.json` and `ui/src/i18n/ru.json` in the same change. If a technical term intentionally stays identical, keep it explicit in both catalogs.
- Keep catalog parity, non-empty translations and interpolation checks in `ui/src/i18n/catalogs.spec.ts`. Add locale-specific cases only for distinct behavior such as pluralization.

# UI testing

- Follow [the shared testing rules](testing.md). Prioritize action targets, disabled mutations, stale responses, navigation and keyboard accessibility.
- Exercise user actions and check their effects. Prefer roles and accessible names for locating controls. Avoid assertions on CSS classes, layout, source text and exact copy. Verify visual changes in the browser.

# Accessibility and verification

- Preserve semantic HTML, keyboard navigation, visible focus states, and accessible labels. Use buttons and links for actions instead of clickable containers.
- Run `npm test` and `npm run build` from `ui/`.
- When browser tooling is available, inspect affected pages at desktop and narrow widths, including loading, empty, and error states where applicable. Check for overflow and compare with existing patterns. Report when browser verification is unavailable.
- When browser tooling is available, check new and structurally changed tables at viewport widths of 360px, 768px and 1440px in both English and Russian. Populate rows with realistic long values and check for horizontal overflow on the page and inside each table container.
- In the PR description, describe how each new or structurally changed table adapts to narrow widths and report the verification results or why browser checks were unavailable.

# Scope

- Keep changes minimal. Do not redesign unrelated pages, add UI libraries without explicit approval, replace the styling system, or abstract hypothetical requirements.
