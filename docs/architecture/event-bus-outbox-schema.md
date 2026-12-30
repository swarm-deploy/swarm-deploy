# Event Bus and Outbox delivery guarantees

A deployment and its completion event must commit together. Otherwise a crash
could leave a successful deployment with no way to notify subscribers. Once
that transaction commits, a subscriber failure cannot undo the deployment.

The [SQLite migrations](../../migrations/sqlite) define the Outbox schema.
The Event module owns persistence and exposes typed [inspection operations](../../internal/modules/event/outbox/inspect.go)
so other modules can check delivery state without decoding stored payloads.

## Transaction boundaries

### Publication (T1)

The [dispatcher](../../internal/modules/event/dispatcher/outbox_dispatcher.go)
registers stable subscription IDs before workers start. Publishing records one
event and one independent delivery for each matching subscription. With no
matches, the Outbox stores nothing. Publishing never invokes a handler inline.

Each publication gets its own ID, even when two events have identical
payloads. Keep subscription IDs and [versioned payloads](../../internal/modules/event/codec/codec.go)
compatible across restarts so workers can resume outstanding deliveries.
Persist only approved fields. Exclude secrets, raw errors, full Compose
definitions and Docker objects.

The [Outbox repository](../../internal/modules/event/outbox/repository.go)
joins the publisher's transaction through its context. Publication errors
propagate to the caller. A rollback removes both the business change and all
its deliveries. A standalone publication starts its own short transaction.

Nested `WithinTransaction` calls share the outer transaction and cannot roll
back independently. Keep the transaction context on one goroutine.

### Claim and ordering (T2)

After T1 commits, a worker claims one due delivery under an expiring lease in
a short transaction. It commits the claim before invoking the handler.

Within a subscription, publication sequence determines order. An earlier
`pending` or `processing` delivery blocks later events even during retry
backoff. A terminal `failed` delivery no longer blocks them. Replaying it can
therefore deliver an older event after a newer one. Projections that replace
current state must guard against stale updates.

Subscriptions progress independently. A Telegram retry cannot force Event
History to repeat a completed delivery. If one consumer depends on another's
result, publish a follow-up event with that result instead of relying on
subscriber execution order.

### Processing and acknowledgement (T3)

The [delivery worker](../../internal/modules/event/outbox/delivery_worker.go)
handles two cases.

- **Database-only subscribers** commit their projection, any follow-up
  publications and the acknowledgement in one transaction. A handler failure
  or lost lease rolls back all three. Workers can process follow-up events
  only after this transaction commits.
- **External subscribers** use `dispatcher.External` to run network calls
  outside the worker's write transaction. The worker acknowledges success in
  a separate transaction. A crash after the external effect but before
  acknowledgement can repeat the effect. Delivery is at least once, so
  consumers must handle duplicates.

## Recovery and cleanup

Only the holder of the current, unexpired lease can acknowledge a delivery.
Unacknowledged work survives a restart. Once a lease expires, another worker
can reclaim the delivery and the previous worker cannot complete it.

After a handler failure, the worker records a retry with backoff in a separate
transaction or marks the delivery as failed when attempts run out. Missing
subscriptions and unsupported payload versions fail immediately. Diagnostics
identify the event, subscription, attempt and failure code without storing
raw handler errors.

A terminal failure remains available for explicit replay or discard. Both
operations affect just that subscription's delivery. The final acknowledgement
or discard removes the event and its deliveries in the same transaction.
Any pending, in-flight or unresolved failed delivery keeps the event available.

See the [claim and acknowledgement checks](../../internal/modules/event/outbox/worker.go)
and the [dispatcher tests](../../internal/modules/event/dispatcher/outbox_dispatcher_test.go),
including `TestWorkerPoolPreservesSubscriptionOrder`, `TestLeaseRecoveryAndFencing`
and `TestProjectionAndChildPublicationRollbackTogether`.

## Requests for node label changes

The HTTP handler publishes `NodeLabelsChangeRequested` after validating the
request and before invoking the Swarm node manager. The recorded request
survives a rejected Docker update. If Outbox publication fails, the handler
logs the error and still calls the Swarm node manager.

## Standalone Docker secret creation

The HTTP handler publishes `SecretCreated` only after Docker returns the new
secret ID. Docker creation and Outbox publication cannot commit atomically.
A crash between them or a failed publication can leave a secret without an
event. The handler logs publication errors and returns the successful Docker
result so clients do not retry an already completed creation.

## Example of independent consumers

Deployments commits a successful attempt, its applied baseline and
`DeploySuccess` together. [Event History](../event-history.md) and Alert
Management process that event independently. History may lag behind the
deployment and has its own retention policy. Reconciliation and the latest
deployments view read the Deployment store directly.

The [Service Catalog](../../internal/modules/resources/service/application/catalog.go)
inspects Docker outside a write transaction. It checks the current baseline
and commits the source event receipt, catalog changes and any resulting
`ServiceCatalogUpdated` publication together. If the worker retries after
that commit, the receipt prevents duplicate changes and follow-up events.
For the current baseline, unchanged catalog data still gets a receipt.
The Assistant can refresh its search index from the committed catalog when
it receives the follow-up event.
