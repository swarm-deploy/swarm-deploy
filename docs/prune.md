# Service Prune Policy

When the effective prune policy is enabled, swarm-deploy removes services missing from the stack's desired Compose file only if the live service has `org.swarm-deploy.service.managed=true`.

[Pause Sync](reconciler.md#pause-sync-policy) protects a paused service from pruning even after removal from Git. Once the pause ends, the next reconciliation can remove it.

Prune policy priority (highest to lowest):

1. Service label `org.swarm-deploy.service.sync.policy.prune` on the live service (set via Compose `deploy.labels`).
2. Stack `stacks[].sync.policy.prune`.
3. Global `gitops.sync.policy.prune`.

When the service is deleted, the `ServicePruned` event will be dispatched.
