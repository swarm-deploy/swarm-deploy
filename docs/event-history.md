# Event history

Open **Events & Alerts** and select **Events** to check deployments,
manual actions and changes in the cluster. For failed deployments,
start with [Alerts](notifications.md#alert-lifecycle).
Use the following attribute names when [querying events](#query-event-history).

| Attribute | Semantics |
| --- | --- |
| `stack_name` | Stack name |
| `service_name` | Service name without the stack prefix |
| `deployment_id` | Persisted desired-state deployment identifier |
| `attempt_id` | Persisted execution attempt identifier |
| `commit` | Source revision |
| `username` | User who initiated the action |
| `node_id`, `node_name` | Swarm node identifier and hostname |
| `network_id`, `network_name` | Swarm network identifier and name |
| `secret_id`, `secret_name` | Swarm secret identifier and name |
| `status` | Event-specific lifecycle status |
| `status_message` | Swarm manager's message when the node left `ready`, if available |

The obsolete `stack`, `service`, `triggered_by`, and `diagnostic` detail keys are
not emitted. Event-specific attributes not listed above also use `snake_case`.
Events recorded before an upgrade can still contain the old keys.

The following table lists events recorded in Event History. You can also use
their names in [`notifications.events`](notifications.md#template-api) except
for `SyncPaused`, `SyncResumed` and `SyncPauseExpired`. For these three events,
`scope` is `stack` or `service`. Only service pauses include `service_name`.

| Type                               | Severity | Category   | Trigger                             | Details keys                                                 |
|------------------------------------|----------|------------|-------------------------------------|--------------------------------------------------------------|
| `DeploySuccess`                    | `info`   | `sync`     | Successful stack deployment         | `stack_name`, `commit`, `deployment_id`, `attempt_id`, `status` |
| `StackOrphaned` | `info` | `sync` | A previously configured stack disappeared from the accepted Git configuration | `stack_name`, `revision` |
| `ServicePruned`                    | `info`   | `sync`     | Orphaned managed service was removed | `stack_name`, `service_name`, `commit`                       |
| `NetworkCreated`                   | `info`   | `sync`     | Managed network was created          | `network_name`, `network_id`, `driver`                       |
| `WebhookReceived`                  | `info`   | `sync`     | Authenticated webhook received and reconciliation scheduling attempted | `queued` (`true` or `false`)                     |
| `SyncManualStarted`                | `info`   | `sync`     | Manual sync run started             | `username` (if present)                                      |
| `SyncPaused`                       | `info`   | `sync`     | Pause created or expiration changed | `scope`, `stack_name`, `service_name` (if applicable), `expires_at` (if set), `username` (if present) |
| `SyncResumed`                      | `info`   | `sync`     | Direct pause removed manually | `scope`, `stack_name`, `service_name` (if applicable), `username` (if present) |
| `SyncPauseExpired`                 | `info`   | `sync`     | Expired pause removed during sync | `scope`, `stack_name`, `service_name` (if applicable), `expires_at` |
| `NodeJoined`                       | `info`   | `swarm`    | New node joined the swarm           | `node_id`, `node_name` (if present), `role` (if present)      |
| `NodeLabelsChangeRequested` | `info` | `security` | A validated request to set or remove a node label | `node_id`, `action` (`set` or `remove`), `key`, `value` (for `set`), `username` (if known) |
| `NodeConnected`                    | `info`   | `swarm`    | Swarm node became ready             | `node_id`, `node_name` (if present), `status`                 |
| `NodeDisconnected` | `alert` | `swarm` | A node left `ready` or disappeared while `ready` | `node_id`, `node_name` (if present), `status`, `status_message` (if present) |
| `ServiceMissed`                    | `alert`  | `sync`     | Desired service is absent in swarm state | `stack_name`, `service_name`, `commit`                  |
| `ServiceDrifted`                   | `warn`   | `sync`     | Existing service differs from desired state | `stack_name`, `service_name`, `commit`, `reason`       |
| `ServiceDriftFixed`                | `info`   | `sync`     | Live service state is confirmed converged | `stack_name`, `service_name`, `commit`                  |
| `ServiceReplicasIncreased`         | `info`   | `sync`     | Service replicas count increased    | `stack_name`, `service_name`, `previous_replicas`, `current_replicas`, `username` (if present) |
| `ServiceReplicasDecreased`         | `info`   | `sync`     | Service replicas count decreased    | `stack_name`, `service_name`, `previous_replicas`, `current_replicas`, `username` (if present) |
| `ServiceRestarted`                 | `info`   | `sync`     | Service restarted                   | `stack_name`, `service_name`, `username` (if present)        |
| `SecretCreated` | `info` | `security` | Standalone Docker secret created through swarm-deploy | `secret_id`, `secret_name`, `username` (if known) |
| `UserAuthenticated`                | `info`   | `security` | User passed web authentication      | `username`                                                   |
| `AssistantPromptInjectionDetected` | `warn`   | `security` | Assistant prompt injection detected | `detector`, `username` (if present) |

Filter by `NodeLabelsChangeRequested` to see label changes requested through
swarm-deploy. It records additions and updates as `set` and deletions as
`remove`. The event is published before contacting Docker, so it can also
appear when the requested Docker operation fails. A `set` request can carry
an empty `value`.

`SecretCreated` records successful calls to `POST /api/v1/secrets`, including
requests from the UI. It excludes deployments, external Secret Managers and
direct Docker CLI or Engine API calls. The event never contains the secret
value or description.

Filter by `NodeDisconnected` to see what the manager reported when swarm-deploy
first observed the disconnect. For example, `heartbeat failure` means the manager
stopped receiving heartbeats. Check the node journal for a reboot or Docker
restart before attributing the outage to the network. A later change from
`unknown` to `down` leaves the original event intact and creates no second
alert. A node missing from the list has `status=missing` and no `status_message`.

`ServiceCatalogUpdated` signals a catalog change to notification subscribers
and has no history entry. History omits the original prompt when recording
an injection detection.

`DeploySuccess` covers the services targeted by that attempt. A later step
such as drift analysis or self-healing can still fail and open a `sync_failed`
alert. Check [Alerts](notifications.md#alert-lifecycle) and the deployment's
attempts for preparation failures, failed rollouts and interruptions. These
failures cannot be configured under `notifications.events`. A deferred retry
does not count as another failed attempt.

Repeated startup failures can trigger a `sync_failed` alert before the rollout
timeout. See [Diagnose a failed sync](reconciler.md#diagnose-a-failed-sync)
to check whether swarm-deploy will retry.

If upgrading from file-based history, keep `event-history.json` as an archive.
swarm-deploy uses SQLite and does not import or delete the old file.

## Query event history

- `GET /api/v1/events` - returns latest stored events
  - optional query filters:
    - `severities` - list of severities (`info`, `warn`, `error`, `alert`)
    - `categories` - list of categories (`sync`, `security`, `swarm`)
    - `types` - list of event types
    - `stack_name` - list of exact `stack_name` attribute values
    - `service_name` - list of exact `service_name` attribute values
    - `since` - inclusive timestamp
    - `limit` - maximum events to return (1-100)
    - `sort` - `time` or `severity`; enables paginated sorting
    - `order` - `asc` or `desc` (default `desc` when paging)
    - `cursor` - opaque `nextCursor` returned by the previous page
- `GET /api/v1/events/{id}` - returns one retained event with the same fields and
  detail semantics as the list API. It returns `404 Not Found` when the ID is
  unknown or the event has been removed by retention.

When `sort`, `order`, or `cursor` is supplied, API pagination returns at
most 50 events by default, ordered by the requested field. If more events
exist, the response includes `nextCursor`; repeat the request with that cursor
and the same sort and filters to fetch the next page.

Existing requests without paging parameters keep the oldest-first response
order. Overview reads `/api/v1/deployments` for recent deployments and uses the
direct event endpoint to open the latest retained webhook receipt reported by
`GET /api/v1/stacks`.

`event.history.capacity` limits the number of retained events. The default
is 500. When capacity is reached, the oldest entries are removed first.
This runtime configuration fragment shows the default.

```yaml
# Event history configuration.
event:
  history:
    capacity: 500
```

For Telegram failures, check [messenger health](notifications.md#messenger-health)
and [delivery diagnostics](notifications.md#validation-and-runtime-errors).
