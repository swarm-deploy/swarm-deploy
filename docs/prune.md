# Service pruning

Removing a whole stack follows the [stack deletion procedure](reconciler.md#delete-a-stack).

**Pruning deletes live services.** It is disabled globally by default.
Before removing a service from Compose, check these settings in order.
The first explicit value wins.

1. The live service label `org.swarm-deploy.service.sync.policy.prune`,
   set in Compose under `deploy.labels`. Use `"true"` or `"false"`.
2. `stacks[].sync.policy.prune` in the stack definitions.
3. `gitops.sync.policy.prune` in the runtime configuration.

Pruning applies only to services missing from the desired stack that carry
`org.swarm-deploy.service.managed=true` in Swarm. A service omitted from an
attempt because it has no changes is still part of the desired stack.

**Keep unmanaged** protects the retained service IDs even if a new stack
uses the same name and enables pruning. Once GitOps successfully applies
a retained service again, normal pruning rules apply to it. A replacement
with another Docker ID does not inherit this protection.

[Pause Sync](reconciler.md#pause-sync-policy) protects a paused service
even after removal from Git. Once the pause ends, the next reconciliation
can delete it. Restoring it in Compose selects the service for deployment
even if pruning was disabled.

Look for `ServicePruned` in [Event History](event-history.md) to confirm
deletion. Closing a drift alert alone does not confirm removal.
