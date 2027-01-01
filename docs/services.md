# Service catalog

Use the catalog to find a service, its image, links and dependencies.
The service page shows repository links for HTTP or HTTPS URLs and for
addresses like `//git.example.com/org/repo` that use the page’s protocol.
Grafana and OpenAPI links can also use relative paths. The page hides
invalid links and links with other schemes.
For the current replica count or the reason a task stopped, open
[Realtime](#inspect-live-tasks).

## Which services appear

- At startup, swarm-deploy scans the cluster once for services in stacks
  and standalone services. Temporary Init Jobs are excluded. The UI can
  open while discovery is still running.
- The catalog updates for a GitOps stack only after swarm-deploy confirms
  all pending service changes. This can take several deployments. A matching
  external entry can become managed. The **External** badge in the stack
  table marks services outside GitOps catalog ownership.
- Manually created services can be missing until the next restart. If
  startup discovery fails or exceeds 30 seconds, the previous catalog
  remains available. Check the controller logs. Discovery does not retry
  until restart. The assistant's search index can lag a catalog update.

Suppose a commit changes both `api` and `worker`, and `worker` is paused.
Even after `api` deploys successfully, the catalog and graph can still
show the previous configuration. Check **Realtime** to see what is running.

A standalone search result opens Realtime filtered to that service.
For API access, `GET /api/v1/services` returns the
[service catalog](../api/resources/services.yaml). Use `full_name` for
the Docker name and `stack` and `name` for the Compose identity. Standalone
services have an empty `stack`. Older entries can lack a Docker ID.

`managed` reports who maintains the catalog entry. It can differ from
the [prune label](prune.md) on the live service. When upgrading from a
catalog without ownership tracking, existing entries are treated as
GitOps-managed regardless of their Docker labels.

## Set a description and type

To override discovery for a service, add these labels to its Compose
definition. This fragment belongs under `services.<name>`.

```yaml
deploy:
  labels:
    org.swarm-deploy.service.description: "Public API for the shop"
    org.swarm-deploy.service.type: "application"
```

Service labels take priority over container labels. Without a description,
swarm-deploy checks `org.opencontainers.image.description` and then
`org.opencontainers.image.title`. For each key it checks the service,
container and image in that order.

The supported types are `application`, `monitoring`, `delivery`, `reverseProxy`,
`database`, `secretManager`, `cronManager`, `deploymentManagementSystem`
and `mcp`. Without a recognized label, swarm-deploy uses the image name
(for example, `postgres` maps to `database`) and defaults to `application`.

## Find a service by its Traefik route

Search for the domain or path from a Traefik HTTP router rule. For example,
this fragment under `services.<name>` adds `app.example.com/api` to **Web Routes**
on the service page after the next catalog update.

```yaml
deploy:
  labels:
    traefik.http.routers.app.rule: 'Host(`app.example.com`) && PathPrefix(`/api`)'
    traefik.http.services.app.loadbalancer.server.port: "8080"
```

The catalog reads Swarm service labels. It lists literal `Host` values,
including alternatives joined by `||`, with an optional `Path` or `PathPrefix`.
The address omits the scheme and backend port. A prefix can match many URLs
and may not serve a page itself.

`traefik.enable=false` skips the service for Traefik discovery. A wildcard,
regex, negation or unsupported condition skips only the affected router.

## Inspect live tasks

1. Open **Realtime**, filter by service, stack or state and expand a service.
2. Select the task by ID and timestamp. Several tasks can share a slot
   after a restart. Open the error or task details to inspect the failure
   and check that task's logs.
3. Refresh to check the replacement task. Automatic refresh defaults to
   five seconds. Choose **Off** to keep a snapshot while investigating.

On a phone, tap a service row to toggle its tasks. Press and hold the row
for half a second to see available actions. On desktop, select **⋯**.

Open **Environment** in task details from Realtime or a node page.
For a [Swarm template](downward.md) such as `{{.Service.Name}}-{{.Task.Slot}}`,
the panel shows the computed value first. Use `{{}}` to switch between
the template and its value. Copy uses the selected form.

SwarmKit computes the value from the inspected task and the latest saved
service and node metadata. The result can differ from the value at container
startup. Missing metadata can produce an empty or partial result. For example,
`{{.Service.Name}}-{{.Task.Slot}}` produces `-1` for slot 1 if the service
is missing from the catalog.

The [task API](../api/resources/services.yaml) keeps the original in `value`
and returns every successful expansion in `resolved_value`, including an empty
string. For literals or SwarmKit errors, the API omits `resolved_value` and
the panel shows the original.

**Runtime actions can interrupt work.** They leave Compose in Git unchanged.

- **Scale replicas** changes a replicated service's desired count. For a
  GitOps service, select [Pause Sync](reconciler.md#pause-sync-policy)
  before scaling if the change should survive reconciliation. If scaling
  fails after pausing, the pause stays active. Retry only repeats scaling.
- **Restart service** temporarily scales the service to zero before
  restoring the previous replica count.
- **Run again** on a replicated job stops its current tasks and resets
  completion progress. Check for side effects before confirming.

## Explore and export dependencies

Open **Graph** and search for a service or endpoint. The graph infers
connections from environment variables and web routes in the catalog.
It does not measure live traffic or determine deployment order.

1. In **Map**, select a service. **Depends on** lists its dependencies.
   **Dependents** lists services that use it.
2. Select the same service again or choose **Focus** to show only its
   direct connections. Switch back to **Map** to include the whole catalog.
3. Choose **Export**. Download PNG for an image, draw.io (`.drawio`) for
   an editable diagram, or Mermaid (`.mmd`) for text. **Copy Mermaid**
   puts the source on the clipboard.

Export uses the whole current view, including services outside the visible
area. A draw.io export preserves dragged positions. Choose **Reset layout**
to restore automatic placement.

## Traefik dependency graph

**Graph** draws a dependency from a service running the `traefik` image
to each service with a [Traefik route](#find-a-service-by-its-traefik-route)
on a shared Docker network, even across stacks. The graph matches network
IDs. Missing IDs and matching DNS aliases alone do not establish a connection.

If two Traefik instances share a network with the same backend, the graph
shows both possible connections. It does not check live router configuration.
The endpoint stays on the backend even when no proxy can be identified.

## nginx dependency graph

The graph follows static HTTP `proxy_pass` destinations in Docker Configs.
It reads `nginx.conf` and its includes, or standalone `nginx.generated.conf`
and `/etc/nginx/conf.d/*.conf` fragments. Includes resolve only to Docker Config
targets on the same service. Files in images, bind mounts and volumes are never read.

When an `ingress-gen` replicated or global job carries the generated config,
the graph assigns its nginx routes to the one nginx service sharing a named
volume with the job. The volume name comes from the service spec. If no nginx
matches or several match, the graph omits those routes. A job that exports
configuration does not serve the endpoints.

The graph reflects declared routes at the last catalog update. It cannot
confirm that nginx reloaded them.
