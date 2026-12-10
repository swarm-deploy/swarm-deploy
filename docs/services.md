# Services catalog

At startup, swarm-deploy lists existing Docker Swarm services once, including managed
and external services in stacks and standalone services. It filters deployment Init Jobs
by their namespaced label before reading environment, configs or image metadata.
Bootstrap runs asynchronously after all event consumers register, alongside HTTP and
the Event worker. HTTP and `DeploySuccess` processing do not wait for discovery.

One shared **30-second deadline** covers listing, enrichment and saving the complete
result. It inherits application lifecycle cancellation. A list failure, deadline or
cancellation discards the incomplete result, retains existing catalog data and logs a
diagnostic. There are no automatic retries. Optional enrichment failures can retain the
listed service's basic identity and spec, but cancellation stops the whole pass.

The `services` table in `<dataDir>/swarm-deploy.sqlite` has a nullable `managed_by`
column: `'gitops'` means GitOps owns the catalog row; `NULL` means external ownership.
Migration `0020_service_catalog_ownership.sql` assigns `'gitops'` to **every existing
row**, independently of Docker labels. Docker identity and the API `managed` flag remain
in the existing JSON payload. Catalog ownership does not change the meaning of that flag.

Bootstrap inserts external entries and updates/removes only external entries. It skips
conflicts with GitOps-owned rows, including services adopted while discovery was running.
It removes absent external entries only after a complete successful discovery. The
`DeploySuccess` subscriber can adopt external entries, updates the managed part of its
stack, and removes only stale GitOps-owned entries, preserving external neighbors.
Ownership conditions are enforced by SQL inside the write transaction.

`internal/modules/resources/service/application` coordinates both operations:
`ReplaceUnmanagedSnapshot` applies discovery; `ApplyDeployment` applies deployment data
with existing source receipt and current-baseline guards. Catalog also owns discovery,
Docker inspection and a shared enrichment path for environment, image labels, configs,
metadata and web routes. It loads the sanitized desired snapshot for deployments, keeping
the desired image and config payload precedence distinct from live observations.
Bootstrap only supplies the lifecycle deadline; the subscriber only forwards deployment
facts. Catalog collects data outside the write transaction. The repository
owns SQL and actual change detection; the application atomically commits catalog changes
and `ServiceCatalogUpdated` through the existing Outbox. Neither operation emits a
catalog event for unchanged data; a new deployment receipt may still be saved.

An empty event `StackName` requests a full refresh of the final catalog, including both
GitOps-owned and external entries. A non-empty stack requests a stack-scoped refresh.
Assistant RAG consumes these events asynchronously, so the index may briefly lag updates.
Resources does not invoke Assistant directly.

There is no service watcher or periodic catalog reconciliation: services created manually
after the startup pass are discovered on the next restart. Standalone GitOps adoption,
stack selection and removal of the original Docker service remain outside this change.

The stack service table displays **Managed** for services labelled
`org.swarm-deploy.service.managed=true` and **External** otherwise. Standalone services
are discoverable through catalog search and Realtime; search opens Realtime filtered
to the standalone service rather than a stack details route. Assistant `service_list`
and RAG expose the same safe Docker identity and managed state; RAG documents exclude
environment values.

You can retrieve collected metadata via API:

- `GET /api/v1/services`

Response item fields:

- `name` - service name inside a stack, or the Docker name for a standalone service
- `stack` - stack name; empty for standalone services
- `docker_id` - Docker service ID (empty for legacy catalog entries without live inspection)
- `full_name` - full Docker service name, including any stack prefix
- `managed` - whether the GitOps managed label is true
- `description` - resolved service description
- `type` - one of: `application`, `monitoring`, `delivery`, `reverseProxy`, `database`
- `image` - service image reference

## Description resolving strategy

Priority (top to bottom):

1. Service label `org.swarm-deploy.service.description`
2. Container label `org.swarm-deploy.service.description`
3. Label `org.opencontainers.image.description` (service -> container -> image)
4. Label `org.opencontainers.image.title` (service -> container -> image)

## Type resolving strategy

Priority (top to bottom):

1. Service label `org.swarm-deploy.service.type`
2. Container label `org.swarm-deploy.service.type`
3. Built-in image dictionary by normalized image name (for example `postgres -> database`, `traefik -> reverseProxy`)
4. Fallback to `application`
