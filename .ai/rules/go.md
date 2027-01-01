---
name: go
description: Rules for writing code in Go
globs: ["**/*.go"]
apply: by file patterns
---

## Design Principles

Prioritize SRP and cohesive responsibility boundaries; apply dependency inversion where it improves the design. These principles do not authorize changes to established module ownership or architecture.

### Single Responsibility Principle (SRP)

- Each component must have one clearly defined responsibility and one primary reason to change.
- Before modifying a component, identify its primary responsibility. If the requested behavior belongs to a different responsibility, place it in the appropriate existing component or extract a focused component without changing module boundaries.
- Keep components focused on a single domain concern or cohesive workflow.
- Separate unrelated responsibilities such as domain evaluation, orchestration, persistence, and external I/O.
- Place behavior in the component that owns the corresponding responsibility.
- Avoid god objects that accumulate unrelated methods, dependencies, and business rules.
- Do not split cohesive components merely to reduce file size, method count, or lines of code.
- Prefer extracting a focused component when an existing component accumulates distinct responsibilities.

### Responsibility Separation

- Before implementing a component, identify the distinct decisions it makes and the effects it performs.
- Separate domain decisions from orchestration and state mutations when they have independent reasons to change.
- Prefer focused components for independent domain rules rather than accumulating them in a central coordinator.
- Keep orchestration components focused on coordinating existing responsibilities, not implementing their business rules.
- Domain decisions should be independently testable without requiring unrelated side effects.
- Do not introduce additional layers when responsibilities are already cohesive.

### Dependency Inversion

- Business logic must not depend directly on infrastructure implementation details.
- Respect existing module boundaries and dependency contracts.
- Prefer constructor injection for external dependencies.
- Reuse existing interfaces and abstractions before introducing new ones.
- Do not introduce interfaces solely for mocking or hypothetical extensibility.

### Simplicity

- Prefer simple, cohesive components over additional abstraction layers.
- Avoid components that merely delegate calls without owning meaningful behavior.
- Do not introduce abstractions without a concrete need.
- Refactoring must preserve existing architectural boundaries unless explicitly approved.
- Before completing a Go implementation, review changed components for responsibility mixing, unnecessary abstractions, redundant interfaces, dependency direction violations, and behavioral contract changes. Simplify where possible without changing established architecture or expanding task scope.

## HTTP error handling

- Keep HTTP status and public error mappings in the webserver. Match known domain errors with `errors.Is` or `errors.As` and use `httpresponse.WithCode` with a stable `faults.Code`, explicit public message and original cause.
- Keep `faults.Coded` for diagnostic classification. Preserve the cause chain. Never expose an arbitrary `err.Error()`, `FaultSummary()` or nested fault code, or derive retry advice from `Temporary()`.
- Map the outcome of the operation first when several causes match. A partially completed mutation can require different recovery from a rejected request.
- Let the common error handler handle unknown failures. After committing a stream or download, stop on failure and log it without appending a JSON error.

## Docker API Boundary

- **All new Docker Engine / Docker Swarm API operations MUST go through `internal/swarm`.** Other packages must use the managers exposed by `internal/swarm`; they must not call Docker SDK client methods directly or introduce parallel Docker API clients/adapters.
- If an operation is missing, extend the appropriate `internal/swarm` manager interface and implementation, including mocks and tests where relevant.
- Docker SDK **data types** (for example, `dockerswarm.ServiceSpec`, `mount.Mount`, and Docker network options) may be used directly by other packages. Do not introduce wrapper DTOs that merely duplicate these complex SDK types.
- Existing direct Docker API calls outside `internal/swarm` do not require unrelated refactoring in every task, but must not be copied or expanded. Migrate them when working on the corresponding integration or in an explicitly scoped refactor.

# Comments
- Each interface method must have a comment.
- Each structure exported field must have a comment.

# Database and SQL
- Build SQL queries in Go using `github.com/doug-martin/goqu/v9` (goqu). Use the appropriate dialect, `Prepared(true)`, and bound arguments for dynamic values. Do not build queries by concatenating or formatting SQL strings.
- Follow the **Model Repository** pattern: keep domain models separate from persistence, and encapsulate database reads and writes in repositories. Follow existing module conventions (`model` for models, `modelstore` for repositories where applicable).
- Application services, controllers, and HTTP handlers must access persistence through repository methods rather than constructing or executing SQL directly.
- Reuse existing repository contracts and `internal/storage` transaction abstractions. Use `goqu.L` only for SQL expressions the builder cannot express, without interpolating dynamic values. Raw SQL migration files are exempt.

## Repository filters

- Define separate module-owned structs for the operations callers need: `FindFilter` for one record, `ListFilter` for a collection and `ExistsFilter` for presence checks. Add criteria to the relevant filter instead of adding methods per field. Declare shared fields explicitly without embedding a common filter.
- Expose only fields used by callers. A single record ID belongs in `FindFilter`. Add `IDs` to `ListFilter` only for batch reads. Keep ordering and limits in `ListFilter`.
- Use value fields by default. Zero values omit conditions unless part of an exact key (for example, an empty stack for an unstacked service). Combine fields with AND and values within one slice with IN.
- Share SQL predicates inside the repository where useful. Apply them before sorting or limiting results. Avoid reading an entire catalog to filter it in the caller.
- For optional lookups, `Find(ctx, filter) (*T, error)` returns `nil, nil` for a missing key or no match. Report ambiguous matches. For the latest record, request an explicitly ordered list with a limit of one.
- Preserve specialized operations with distinct semantics or result shapes. Keep filter types local to the owning module.

# Go Logging Rules

- **Primary Library**: Always use the `log/slog` standard library for all logging needs.
- **Format**: Ensure all logs are structured (JSON format where possible) using key-value pairs.
- **Error Handling**: When logging an error, use `slog.ErrorContext`.
- **Avoid**: Never log secrets, credentials, or personally identifiable information (PII).
- Always log with Go context. Use `slog.InfoContext` instead of `slog.Info`

# Go Testing
- Follow [the shared testing rules](testing.md). Use table-driven tests for cases that share setup and assertions. Keep a single scenario direct.
- Use `github.com/stretchr/testify/require` for preconditions and `github.com/stretchr/testify/assert` for independent checks. Prefer `ErrorIs` or `ErrorAs` for typed failures.
- Use `testing/synctest` for timers, retries and deadlines when possible. Synchronize concurrent work explicitly.
- Call handlers and application services directly with typed inputs. Use generated mocks for dependencies. Avoid round trips through generated HTTP clients and routers to test business logic.
- Limit `net/http/httptest` to middleware, centralized HTTP error handling, SSE and nontrivial external HTTP contracts (for example, provider-specific requests, streaming or retries).
- Keep all `httptest` usage in memory. Use `NewRequest` or `NewRequestWithContext` with `NewRecorder`, or `NewTestServer(t, handler)` with its `Client()` or transport. Never use `NewServer`, `NewTLSServer`, `NewUnstartedServer`, `Start` or `StartTLS`. Do not replace these with a socket listener in HTTP unit tests.

## Mocking
- Do not write handwritten fakes, stubs, or mocks when the task requires mocking dependencies.
- For mocks always use `go.uber.org/mock/gomock` and generated mocks.
- Place generated mocks next to the package that owns the mocked interface.
- Do not introduce ad-hoc test helper types that imitate production interfaces unless explicitly requested.

# Configuration
- Runtime configuration is loaded from YAML; its types and validation live in `internal/config/` (see `Config.Spec` in `internal/config/config.go`).
- For runtime configuration changes, follow the documentation and example requirements in `AGENTS.md`.
- Load supported sensitive configuration values from mounted files (for example, `specw.File` for the age identity file); never log secret values.

# Events and Notifications
- Event types and payloads are defined in `internal/modules/event/events/`.
- Durable event delivery is implemented in `internal/modules/event/outbox/`.
- Notification configuration types live in `internal/config/`.
- Keep `docs/event-history.md` and `docs/notifications.md` consistent with relevant public contract changes.

## Structure initialization
- For DTO use default initialization.
- For service components use constructor functions like New{StructName} to initialize structs. In structure methods not repeat dependency validation.
- Do not use nil-guard for injected dependencies.
- All injected dependencies are mandatory unless explicitly marked optional.
- Never mask wiring errors with fallback behavior.

## Tracing

- To record an error in a span, use `tracing.FailSpan`

- Define application-owned OpenTelemetry span and span-event attribute keys centrally in `internal/shared/tracing/keys.go` using `attribute.Key`.
- Use the shared `tracing` keys when recording attributes; do not introduce inline string literals for application-owned attribute keys or duplicate existing keys locally.
- Preserve semantic value types (for example, record counts and durations as numeric attributes instead of strings).
