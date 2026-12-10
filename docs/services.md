# Services catalog

At startup, swarm-deploy lists existing Docker Swarm services once, including managed
and external services in stacks and standalone services. It filters deployment Init Jobs
by their namespaced label before reading environment, configs or image metadata. The
complete snapshot atomically replaces the existing `services` catalog in
`<dataDir>/swarm-deploy.sqlite`. Identity and management fields remain in the existing
JSON payload; no new table or migration is needed. A Docker list failure retains the
previous catalog and allows startup to continue. Optional enrichment failures retain
the listed service's basic identity and spec.

The bootstrap runs after all catalog consumers register and before the Event worker or
normal traffic starts. A changed snapshot queues a full-catalog `ServiceCatalogUpdated`
refresh for Assistant RAG in the same transaction. An unchanged snapshot emits no event.
There is no service watcher or periodic catalog reconciliation: services created manually
after startup are discovered on the next restart. Standalone GitOps adoption and removal
are deferred to PR 2.

After a successful deployment, the existing `DeploySuccess` subscriber continues to
replace that stack's catalog and publish its stack-scoped update. Event consumers run
asynchronously, so the catalog and Assistant index may briefly lag these updates.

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
