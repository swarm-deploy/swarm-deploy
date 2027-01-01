---
name: architecture
description: Existing module responsibilities, dependency boundaries, and architectural constraints for all coding tasks
apply: always
---

# Architecture boundaries

Read this rule before modifying code. Identify the affected modules, their callers,
and the contracts being used before choosing where an implementation belongs.
This describes the current architecture, not a redesign or a future deployment mode.

Responsibilities and interactions below describe **current implementation**. Invariants
preserve **established decisions** from repository instructions, documented contracts,
and their implementation.
Changes to ownership, dependency direction, or architectural contracts require explicit
maintainer approval. Approval of a task does not imply approval of architectural changes.

The directories under `internal/modules` are covered below. Supporting boundaries
are documented separately. `cmd/swarm-deploy/main.go` and each module's `module.go`
assemble dependencies through module-specific inputs. An exported Go package or a shared
database does not by itself authorize a new cross-module dependency.

## GitOps

Path: `internal/modules/gitops`.

### Responsibilities

- Own Git access, revision-pinned source reads, sync scheduling, stack queue admission, reconciliation, drift detection, and self-heal decisions.
- Own Compose self-heal policy proposals and publish their branches from isolated write checkouts.
- Prepare effective desired state: image policy, env files, bind paths, Downward injection, managed labels, and config/secret name rotation.
- Own GitOps runtime/sync state, configured-network reconciliation, and rotated-resource cleanup scheduling.

### Non-responsibilities

- Deployment/Attempt creation, terminal outcome selection, retry eligibility, and interrupted-Attempt recovery belong to Deployments.
- Native application ServiceSpec construction and service application belong to the Deployments execution pipeline.

### Dependencies and Interactions

- `controller/stackloop/reconciler.go` uses `deployments/controller.Executor.Execute` and `ExecuteService`; the public execution call is synchronous even though sync runs dispatch stacks asynchronously.
- `controller/controller.go` acquires process ownership before calling `Executor.Recover` and starting reconciliation. GitOps coordinates when recovery runs; Deployments performs it.
- `deployment/projection.go` consumes completion events and reads through the Store exposed by the Deployments module. Reconciliation also updates GitOps runtime state directly for preparation failures, drift, and no-Attempt results.
- Uses `git.Repository`, `compose.FileLoader`, `configstore.ConfigStore`, Swarm managers, Event publication, shared storage, and metrics. `networkloop` handles networks from runtime configuration; Deployments handles Compose networks. No-Attempt pruning reuses `deployments/pruner.ServicePruner`.

### Architectural Invariants

- Preserve one active operation per stack, latest waiting revision semantics, and revision-pinned input; a later pull must not change an active operation's inputs (`docs/reconciler.md`).
- Deployment completion reaches consumer projections through events, never a callback from Deployments. A sync dispatch or preparation failure is not a completed deployment.
- Preserve source/effective-state separation and self-heal/externally managed replica policies. Do not move drift decisions into Deployments or execution lifecycle decisions into GitOps.

## Deployments

Path: `internal/modules/deployments`.

### Responsibilities

- Own Deployment/Attempt lifecycle, execution deadlines, retries, supersession, interrupted-execution recovery, history, successful baselines, sanitized desired snapshots, and comparisons.
- Own synchronous stack/single-service execution, secret decoding, Init Jobs, native resource reconciliation, service application, convergence observation, failure classification, and deployment-specific pruning.
- Within `deployer`, `converter` constructs final application specs; `networks` and `resources` reconcile dependencies; `services` applies specs; `initjob` owns temporary job services; `waiter` evaluates rollout results and diagnostics.

### Non-responsibilities

- Git synchronization, desired-state preparation policy, stack scheduling, drift detection, and consumer projections belong outside this module.
- Alert lifecycle, notifications, and catalog updates belong to event consumers.

### Dependencies and Interactions

- `domain` owns deployment models and desired-state snapshots; `infrastructure/repository` implements the Deployment Store. `module.go` exposes the Store alongside `controller.Controller`. `controller/controller.go` exposes `Executor` (`Execute`, `ExecuteService`, `Recover`); `controller/service.go` and `controller/completion.go` persist lifecycle state and publish Event contracts through shared storage transactions.
- `deployer/pipeline.go` consumes prepared in-memory Compose and Swarm manager interfaces; registry auth comes from `registry.AuthManager`. Single-service remediation does not create a stack Deployment or run Init Jobs.
- For successful unchanged executions, `Controller` shares one live-service observation between registry credential maintenance and the GitOps pruning/drift pipeline through `ExecuteResult`; GitOps reads services itself only when no observation was returned.
- Module wiring receives deployment-owned settings and explicit composition inputs. Docker operations use Swarm managers. It does not import the GitOps module.

### Architectural Invariants

- Preserve `internal/modules/deployments/AGENTS.md`: no GitOps dependency, Docker CLI, direct Docker SDK operations, parallel transaction infrastructure, or consumer-projection callbacks.
- Persist an Attempt before external apply; commit terminal state, successful baseline when applicable, and completion publication atomically. Do not derive completion from Event History or catalog freshness.
- Preserve converter ownership and the native pipeline contract in `docs/compose-converter.md`; convergence semantics include specification-only verification for externally managed replicas, not a universal health check.
- Keep secret payloads transient and snapshots/diagnostics/events sanitized. The existing maintainer-approved exception is original Init Job logs stored only in `deployment_init_jobs`; it does not extend to other persistence or telemetry.

## Release Management

Path: `internal/modules/releasemanagement`.

### Responsibilities

- Own service-scoped Release identity, descriptions, Release-to-Deployment links, persistence, pagination, and read-only queries.
- Project release metadata from existing Deployment lifecycle events when enabled.
- Keep Release models in `domain`, the SQL repository in `infrastructure/repository`, and the lifecycle event projection in `application/subscriber`.

### Non-responsibilities

- Deployment/Attempt status, commits, diagnostics, execution, or lifecycle event publication remain owned by Deployments.
- Release body acquisition from GitHub or other providers, UI, and user-facing HTTP endpoints are outside this module.
- Notification delivery and assistant orchestration remain owned by their modules.

### Dependencies and Interactions

- `module.go` wires the SQL repository and registers the transactional durable DB subscriber from `application/subscriber` for `DeploySuccess`, `DeployFailed`, and `DeployInterrupted` only when `releaseManagement.enabled` is true. It is external to Deployments, but is not a `dispatcher.External` network-I/O consumer.
- The subscriber uses the public Deployments Store to load service-scoped metadata from the persisted desired snapshot by `deployment_id`; it does not rely on in-memory `StackDefinition`.
- Notifications independently read the same Deployments snapshot for `DeploySuccess` presentation and never read Release Management tables. Assistant tools use the read-only Release Management Reader.

### Architectural Invariants

- One Release identity belongs to exactly one `stack_name + service_name`; one Release can link to multiple Deployments, and one Deployment can link to multiple Releases.
- Release metadata stays outside effective Compose and every deployment/service digest identity, while remaining in the persisted desired snapshot for durable replay.
- The module owns only `releases` and `release_deployments`. `deployment_id` is a logical cross-module reference without a foreign key, and no Deployment status is duplicated.
- Deployments never imports or invokes Release Management. Projection follows lifecycle events and target services only.

## Event

Path: `internal/modules/event`.

### Responsibilities

- Own event types/envelopes, safe versioned codecs, subscriber registration, durable Outbox publication/delivery, replay/discard, and independently retained Event History.
- Provide event metrics and user enrichment.

### Non-responsibilities

- Selecting deployment outcomes, deciding alert lifecycle, or coordinating transactions across business-module side effects.
- Event History is not the Deployment repository or the Outbox delivery queue.

### Dependencies and Interactions

- Publishers use `dispatcher.Dispatcher.Publish`; subscribers implement `Handle(context.Context, events.Envelope)` with stable subscription IDs. `dispatcher.External` marks network-I/O consumers.
- `outbox.Repository` uses shared storage; `outbox.Worker` processes committed deliveries. `history.SQLStore` and event metrics are ordinary subscribers.
- `module.go` takes the history capacity and user-enrichment setting from the composition root and wires Event's own history and metrics subscribers.

### Architectural Invariants

- Publication never invokes subscribers inline. Preserve publisher transaction, worker claim, and subscriber/ack transaction separation (`docs/architecture/event-bus-outbox-schema.md`).
- DB-only projections and their ACK commit together; external I/O runs outside the database transaction and is at-least-once. Consumer failure cannot roll back the publisher's committed outcome.
- Preserve stable IDs, codec/schema compatibility, ordering/deduplication guards, and safe payloads. Do not serialize arbitrary Compose, raw errors, secrets, or Docker objects into the Outbox.

## Alert Management

Path: `internal/modules/alertmanagement`.

### Responsibilities

- Turn deployment/preparation, Git access, node connectivity, configuration, and drift events into persisted incidents.
- Own fingerprints, failure streaks, occurrence counts, open/resolved state, Findings, and alert lifecycle publications.

### Non-responsibilities

- Executing deployments, observing Docker directly, repairing services, or delivering messages.
- Low-level failure classification belongs to the source error producers; this module extracts `faults.Coded` rather than reinterpreting Docker strings.

### Dependencies and Interactions

- `domain` owns alert models and the Store contract; `infrastructure/repository` implements persistence and source projection receipts. `module.go` assembles the components and registers the Event subscription.
- `application/subscriber.TransactionalSubscriber` orders and deduplicates source events through its narrow `LatestConsumer.ConsumeLatest` contract.
- `application/subscriber.Subscriber` routes each accepted event to an evaluator in `application/evaluators` and applies its ordered actions through `Lifecycle` in the same transaction. Evaluators own domain rules and can read configuration and the alert store.
- `application/lifecycle.Lifecycle` uses `domain.Store` to maintain streaks, occurrences, incident state, and Findings. It selects recipients and publishes `AlertOpened` and `AlertResolved` snapshots for Notifications. The API and Assistant query the same alert store.

### Architectural Invariants

- Preserve transactional alert state, source receipt, and follow-up publication; delayed/replayed events must not regress newer incident state.
- Keep concise Finding summaries separate from technical diagnostics and preserve typed fault codes. Delivery failure must not redefine an alert or deployment outcome.

## Notifications

Path: `internal/modules/notifications`.

### Responsibilities

- Own Telegram/custom-webhook transports, notification routes, payloads and templates, transport receipts, and per-recipient alert message links/actions.
- Recover configured and persisted alert destinations and deliver opening/resolution transitions.

### Non-responsibilities

- Deciding whether an incident is open/resolved, determining deployment success, or implementing another durable event bus.

### Dependencies and Interactions

- The composition root initializes Notifications after Event and before the worker starts. Notifications registers event and alert deliveries as external subscribers through Event's dispatcher.
- `notifications/eventnotify` owns the mapping from events to notification payloads and the standard templates. Configuration validation uses its reference payloads.
- Alert notifications consume `AlertOpened` and `AlertResolved` and use Alert Management kind constants to choose message formatting. Notifications uses Event's typed Outbox inspection contract to recover subscriptions, read retained opening recipients, and protect replayable lifecycles during cleanup. Its Store uses shared storage only for `notification_messages`.

### Architectural Invariants

- External sends run outside publisher/subscriber DB transactions. Preserve at-least-once delivery and receipt-based replay protection; do not claim exactly-once transport delivery.
- Preserve physical recipient identity and stored message links across configuration alias changes. Notification transport state does not own alert state.

## Cluster

Path: `internal/modules/cluster`.

### Responsibilities

- Own the persisted node read model and repository contract in `domain`, the SQL implementation and identity tracking in `infrastructure/repository`, and the node collector in `infrastructure/collector`.
- Observe live Swarm node state and publish node join and connectivity facts through Event.
- Expose the optional Node Journal read integration through a Cluster-owned port and gRPC adapter.

### Non-responsibilities

- Live Docker node operations, label mutations, and placement observations belong to `internal/swarm`.
- Alert lifecycle and notification decisions belong to their respective modules.

### Dependencies and Interactions

- The collector uses Swarm managers and the shared Docker event stream, converting live observations to its own node model before persistence.
- HTTP and Assistant read the persisted node snapshot through Cluster's repository. Resources does not depend on Cluster.
- HTTP and Assistant read retained Docker events through Cluster's Node Journal port when `cluster.journal.endpoint` is configured; an empty endpoint disables the integration.
- The composition root initializes Cluster after Event and runs its collector as a separate entrypoint.

### Architectural Invariants

- Keep the `nodes` and `node_identities` tables and existing payload format compatible.
- Replace snapshots, record identities, and publish node facts in one shared storage transaction.
- Preserve bounded subscription, retry and resync semantics. The snapshot is an eventually consistent observation, not a live placement guarantee.
- Keep Node Journal optional and read-only; it does not add cluster migrations or direct Docker access.

## Cron

Path: `internal/modules/cron`.

### Responsibilities

- Own the optional Cron Controller read and operation ports, the gRPC client adapter (with optional mTLS), and controller error translation.

### Non-responsibilities

- Scheduling, Docker Swarm execution, and SQLite persistence and migrations belong to Cron Controller.
- HTTP CSRF and authentication policy, UI presentation, and assistant prompt orchestration belong to the respective consumers.

### Dependencies and Interactions

- `module.go` creates the gRPC client when `cron.endpoint` is configured.
- The HTTP server receives the Cron `Client`, which exposes service history, artifact pages and manual launch by Swarm service ID. Assistant receives the narrow `Launcher` port (read-only history/artifacts plus manual launch by Swarm service ID).
- `cmd/swarm-deploy/main.go` closes the module on shutdown. Cluster's read-only ports remain independent of Cron operations. Assistant has no access to the gRPC client, SQL, or the Docker SDK through this integration.

### Architectural Invariants

- An empty `cron.endpoint` disables the integration and leaves both ports nil.
- Omitting `cron.tls` connects over plaintext gRPC for trusted internal networks; setting any `cron.tls` field requires full mTLS with explicitly configured trust and client identity.
- Connection establishment does not block startup. Network failures are surfaced to Cron consumers and do not block GitOps or appear as empty history.

## Resources

Path: `internal/modules/resources`.

### Responsibilities

- Own persisted network/secret observations, service metadata enrichment, known-app/type discovery, web routes, resource relations, and inferred service dependency graphs.
- Own discovery and supported controller calls for external Secret Managers (`secretmanager.Domain.List`, `Create`, `Sync`). External providers/controllers own their reconciliation.

### Non-responsibilities

- Git desired-state reconciliation, Deployment/Attempt lifecycle, or alert decisions. The dependency graph does not prescribe deployment ordering.
- `deployments/deployer/resources` owns deployment-time config/secret reconciliation; it is distinct from this catalog module.

### Dependencies and Interactions

- Network/secret collectors use Swarm managers and the shared Docker event stream.
- `module.go` wires `service/application.Catalog` and subscribes service metadata to `DeploySuccess`. `service/application/subscriber/subscriber.go` is an event adapter that passes the source event ID and `DeploySuccess` to `Catalog.ApplyDeployment`.
- `service/bootstrapper.go` is a lifecycle adapter that calls `Catalog.ReplaceUnmanagedSnapshot`. The composition root runs it once as a concurrent lifecycle entrypoint after consumers register; HTTP, the Event worker and `DeploySuccess` do not wait. One lifecycle-derived 30-second deadline covers discovery, enrichment and persistence; cancellation discards incomplete results without retries.
- `service/application` owns both catalog use cases: `ReplaceUnmanagedSnapshot` and `ApplyDeployment`. Catalog owns Docker discovery/inspection, Init Job exclusion, sanitized desired-snapshot reads through the public Deployments Store, and the shared service enrichment path (environment, image labels, config payloads, metadata and web routes). It collects data outside write transactions, then coordinates repository writes and `ServiceCatalogUpdated` publication through the existing Outbox in one shared storage transaction. Deployment application also preserves the current-baseline guard and source receipt; unchanged catalog data can commit a new receipt without a child event.
- API/assistant use resource repositories and `graph.Builder`; Assistant RAG consumes catalog updates. Secret Manager calls use the discovered cloud-secrets gRPC adapter.

### Architectural Invariants

- Catalog projections are eventually consistent, not authoritative deployment completion or continuous live health. Preserve source receipts/current-baseline checks during replay.
- Use Swarm managers for Docker operations. Keep external secret creation and synchronization separate; `Create` does not imply `Sync`.
- `service/infrastructure/repository` owns catalog/receipt SQL, database-enforced ownership conditions and actual change detection; it never publishes events. `service/application` contains no SQL; bootstrap and subscribers do not collect/enrich metadata or duplicate its transaction/publication orchestration.
- `services.managed_by='gitops'` denotes GitOps ownership; `NULL` denotes external ownership. Migration backfills every legacy row to GitOps independently of labels. Bootstrap inserts external rows and only updates/deletes external rows, preserving GitOps conflicts at write time. Deployments adopt matching external rows and prune only stale GitOps rows within their stack. The API/UI managed flag is derived solely from catalog ownership, not the Docker managed label or a JSON payload field.
- Both application operations publish only for actual catalog changes. Empty `ServiceCatalogUpdated.StackName` requests a full refresh reading the final combined catalog; non-empty scope refreshes the stack. Assistant remains an event consumer.

## Recommendations

Path: `internal/modules/recommendations`.

### Responsibilities

- Analyze effective stack definitions for operational/configuration recommendations and replace the stored recommendations for that stack.
- Own analyzer composition, recommendation models, and their persistence/query contract.

### Non-responsibilities

- Current recommendation analysis does not apply fixes or edit Git. A future fix workflow may propose changes and create Git PRs after approval; it must not take over deployment execution, incident lifecycle, or failure diagnostics.

### Dependencies and Interactions

- `module.go` subscribes to `DeploySuccess`/`DeployFailed`; the subscriber explicitly loads sanitized desired state through the Store exposed by Deployments.
- `domain` owns recommendation models; `infrastructure/repository` contains the Store contract and SQL implementation. `application/analyzer.StackAnalyzer` works on Compose-backed models; the scheduled-service analyzer consults configuration. `application/recommender.Recommender` writes through the Store; API/assistant read it. The deploy event projection lives in `application/subscriber`.

### Architectural Invariants

- Analysis produces advice without mutating desired or live state. Preserve `application/subscriber/sqlite_subscriber.go` ordering guards so delayed events cannot overwrite newer results.
- Recommendation analysis depends on the Deployments-owned Store, not on GitOps.

## Aggregation

Path: `internal/modules/aggregation`.

### Responsibilities

- Build read-only projections across existing source modules for multiple consumers.
- `envreader` reads environment entries from caller-supplied Swarm specs. For Task Details it combines the inspected task with saved Resources and Cluster metadata and delegates template expansion to SwarmKit. Consumers own value presentation and encoding.
- `application/deploymenttimeline.Builder` combines pinned Git metadata, persisted Deployment/Attempt and Init Job lifecycle facts, and scoped Node Journal evidence into one chronological stream.
- `application/incidentdossier.Builder` builds a bounded, correlated incident dossier (alerts, recent deployments, diagnostics, optional deployment timelines, optional node-incident journal samples, and explicit source completeness) from authoritative stores for reuse by Assistant tools and postmortem generation.

### Dependencies and Interactions

- Builder-owned ports consume the Deployments domain model, Alert Management domain Store, and Cluster journal domain contract. `module.go` adapts Git's `Repository.Show` to metadata without exposing diffs.
- The composition root initializes Aggregation after Deployments, Alert Management, GitOps and Cluster. Assistant receives both shared builders; future HTTP consumers can reuse them directly.
- Source modules do not import Aggregation. Builders own correlation, normalization, deterministic ordering, reduction and completeness; consumers own transport and model guidance.

### Architectural Invariants

- No persistence, reconciliation decisions, source mutation, Docker operations, or Assistant/HTTP-specific DTOs.
- Use only source timestamps; persisted stage statuses do not imply transition times. Missing Git/Journal evidence yields explicit partial completeness.
- Deployment timeline journal reads require attempt windows, exact stack and explicit target service scope; skipped targets and ambiguous overlapping attempts are excluded. Node-incident journal reads in `incidentdossier` are opt-in per caller policy (`AllowNodeJournal`), bounded to each `node_disconnected` alert's window and affected `node_id`, and omit raw event attributes. They include node and container lifecycle events and Docker daemon process restarts.

## Assistant

Path: `internal/modules/assistant`.

### Responsibilities

- Own chat/request lifecycle, conversation history, model clients, self-describing Core/Extended tool loading (`tool_load`), RAG retrieval/indexing, prompt-injection checks, built-in tool orchestration, and 2-phase incident postmortem generation.
- Own user clarification and confirmation for supported mutations via `operation_prepare` / `operation_blocked` and `application/operations`. For self-heal and image pinning, present catalog choices and the plan returned by the application use case.

### Non-responsibilities

- Reimplementing GitOps, deployment execution, incident classification, recommendation analysis, or resource collection.
- Model text does not determine whether a Docker operation or deployment actually succeeded.

### Dependencies and Interactions

- Root `assistant` (`module.go`, `assistant.go`) is a thin composition root exposing the `Assistant` interface and `DisabledAssistant`. `module.go` assembles the RAG pipeline, postmortem service, `tools.Executor` (via `tools.Dependencies` using narrow consumer interfaces from `tools/types.go` and sibling files), and `application/chat.Service`.
- `domain` owns assistant domain models, errors, LLM ports (`Completer`, `Embedder`), and repository ports (`ConversationHistoryRepository`, `ArtifactRepository`, `EmbeddingRepository`, `PostmortemRepository`).
- `application` contains the module's use cases and workflows: `application/chat` (chat service, active run manager, per-conversation history locks), `application/engine` (direct turn execution loop, Core/Extended tool loading and batching, prompt assembly, evidence coverage, request diagnostics), `application/operations` (deterministic collect/confirm/execute workflow, target resolution, terminal result formatting), `application/postmortem` (2-phase incident postmortem service and generator), `application/rag` (semantic/lexical index, restorer, retriever, event subscriber), and `application/guard` (prompt-injection checks).
- `infrastructure/llmprovider` implements the `domain` LLM ports (`Completer`, `Embedder`).
- `infrastructure/repository` contains the concrete SQLite repositories for conversation history, artifacts, RAG embeddings, and postmortems, plus `InMemoryConversationStorage` for bounded process-local turn caching.
- Tools query module repositories, trigger GitOps `Manual`, or use Swarm managers for scale/restart/inspection. These runtime operations are distinct from Git-driven deployments and do not edit Git.
- `target_resolve` grounds fuzzy service/stack names deterministically across Services, GitOps runtime/configured stacks, and open Alerts before falling back to Assistant's semantic RAG index (`ragSemanticFinder` wired in `module.go`).
- `incident_context_get` and `application/postmortem.Service` reuse `aggregation/application/incidentdossier.Builder` so incident investigations and 2-phase postmortems read the same authoritative dossier projection.
- `ServiceCatalogUpdated` drives an external RAG subscriber using Resources and embeddings. Assistant repositories use the shared SQLite file by default and support an optional dedicated file; active requests, pending operations, per-conversation loaded extended tool cache, and the index also have process-local state.
- A dedicated storage startup failure leaves Assistant unavailable for the process lifetime. The web entrypoint returns HTTP 503 for Assistant routes. The main Outbox acknowledges `assistant-rag-index` deliveries and the next healthy startup validates the cache against Resources. If stale, the next catalog event reconciles all stacks. Shared storage failures remain fatal.

### Architectural Invariants

- Preserve `assistant.tools` allowlists (enforced on Core tools, Extended catalog/loading, and execution) and `application/engine`'s rejection of model-initiated mutations. Mutations go through `operation_prepare` -> `application/operations` confirmation and target revalidation.
- Tools use existing module interfaces/managers and authoritative results; do not bypass them with SDK calls, SQL, or model-invented outcomes.
- Deployment tools read through the Store exposed by the Deployments module.

## Supporting boundaries

These are existing packages/adapters, not additional business modules. The mappings
below describe their current role and the established constraints to preserve.

| Area | Responsibilities and dependencies | Outside its responsibility / invariants |
| --- | --- | --- |
| `cmd/swarm-deploy/main.go` | Composition root: shared SQLite, Docker client/Swarm managers, module initialization, worker/server lifecycle. | Wire existing components; do not place reconciliation or domain transitions here. Module containers expose dependencies; runtime components use their injected contracts. |
| `internal/usecase` | Application workflows across modules. `ServiceSelfHealChanger` prepares an exact service target and revalidates it against the Resources catalog before publishing a GitOps self-heal proposal for the requested value. The composition root wires it independently of Assistant. | Natural-language target resolution, chat state, and confirmation belong to Assistant. GitOps owns policy precedence, Compose edits and Git publication. |
| `internal/swarm` | Docker SDK adapter: service/task, image, config, secret, node, network, plugin operations and shared Docker event stream (`interfaces.go`, `swarm.go`, `events.go`). Uses shared faults/tracing. | All new Docker Engine/Swarm operations go through these managers, per `go.md`. No GitOps or deployment orchestration. SDK data types may cross the boundary; duplicate DTOs/parallel clients are not required. |
| `internal/compose` | Compose models, parsing, validation, normalization, referenced-file loading and digests; injectable file reader (`file.go`). `compose.File` also carries service-scoped release descriptors outside effective Compose identity. Uses shared helpers. | No Docker operations or final application ServiceSpec conversion. Repository values stay literal; do not read controller environment variables for interpolation (`interpolation.go`, `docs/reconciler.md`). Release descriptors must not enter `compose.Service`, canonical Compose, or service digests. GitOps supplies revision-pinned reads and preparation policy. |
| `internal/config`, `internal/configstore` | YAML types/loading/defaults/validation and accepted stack/network snapshots; ConfigStore coordinates reload and emits `ConfigurationChanged`. Config references hosting, alert, event and notification contract types. | Configuration does not execute synchronization/deployment. Preserve `StackProvider` and snapshot/readiness semantics; this is not a module-independent leaf package. Keep config docs/examples aligned with changes. |
| `internal/storage`, `migrations/sqlite` | Shared SQLite connection, embedded Goose schema, context-aware transactions and projection helpers (`db.go`, `projection.go`). | Domain repositories own domain queries; services/handlers must not implement SQL. Reuse `storage.Database`, goqu and bound parameters. No parallel transaction infrastructure or sharing a transaction context across concurrent goroutines. Nested `WithinTransaction` calls join the active transaction without savepoints or independent rollback. |
| `internal/registry` | `AuthManager` resolves Docker registry credentials; `ImageVersionResolver` resolves image digests and uses `swarm.ImageManager` for Docker Engine distribution inspection. Used by Deployments and Assistant. | No GitOps scheduling or deployment lifecycle. Keep credentials out of specs, events and logs. |
| `internal/githosting` | `ProviderManager` resolves repository URLs to latest-release adapters. The GitHub adapter also opens pull requests for GitOps proposals. | Git checkouts, reads, pulls, and proposal-branch pushes belong to `gitops/git`. |
| `internal/security` | User context, logging and Event user enrichment; web entrypoints implement authentication/authorization. | Not deployment policy or a separate identity service. Preserve authenticated user propagation through existing request/event contracts. |
| `internal/metrics`, `internal/shared` | Prometheus groups, tracing, build info, filesystem helpers, labels, typed faults, dotenv/image utilities and shared log parsing. Metrics uses Event types; `shared/logparser.Service` uses `swarm.ServiceManager`. | Not a place to relocate business ownership. Shared packages are not all dependency-free. Preserve `faults.Coded` (`Error`, `FaultCode`, `FaultSummary`), sanitization boundaries, and centrally defined tracing keys. |
| `internal/entrypoints/webserver`, `api` | Authenticated REST/SSE/UI serving, request validation, response mapping and query aggregation over module repositories/services and Swarm managers (`handlers/handler.go`). `api/api-server.yaml` is the ogen contract. | No direct SQL/SDK calls or deployment lifecycle implementation. Current handlers also perform standalone scale, node-label and secret operations through managers; not every mutation is a Deployment. Regenerate contracts with `make gen` when editing OpenAPI, per `openapi.md`. |
| `internal/entrypoints/webhookserver`, `internal/entrypoints/healthserver`, `internal/entrypoints/sd` | Authenticate/rate-limit webhook requests and enqueue GitOps work; serve health/metrics; initialize tracing. | Webhook acceptance is queue admission, not deployment completion. Keep transport/startup concerns separate from reconciliation. |
| `cmd/sd`, `internal/entrypoints/cli` | CLI config/Compose linting through existing config/Compose loaders. | No independent deployment engine or parsing rules. |
| `ui` | Vue views/domain components, API clients, stores, routing and reusable presentation components (`ui/src/api`, `ui/src/components`, `ui/src/stores`). | Backend owns durable lifecycle; UI tolerates projection lag. Per `ui.md`, domain components own API calls/status interpretation/actions; common components accept presentation props/slots. Reuse UI Kit and existing API contracts. |
| `internal/testutil`, `e2e`, `tools/compatibility` | Shared test database setup, Swarm end-to-end tests and Docker CLI comparison harness. | Test-only infrastructure is not a runtime dependency or permission to reintroduce Docker CLI into deployment execution. |
