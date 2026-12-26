# Deployment execution guarantees

[Reconciliation](../reconciler.md) can accept a new Git revision while
an earlier deployment is running. The following constraints keep retries,
history and cleanup consistent across that boundary.

## Keep a stack on one revision

GitOps serializes operations per stack. The [sync runner](../../internal/modules/gitops/controller/syncrun/runner.go)
replaces waiting work only after accepting configuration and reconciling
shared networks. A rejected reload preserves the previous work. A failure
after acceptance invalidates waiting work so that a removed or renamed stack
cannot run against the new configuration.

The [queue](../../internal/modules/gitops/controller/stackqueue/queue.go)
keeps the latest pending revision, manual retry intent and changed-stack
priority. Waiting order within each priority survives subsequent dispatches.
If the desired revision returns to the one already running, redundant work
can disappear. A manual retry must still run. Cleanup shares the same
exclusion and uses the last valid dispatch.

Each operation reads Compose and referenced files at its captured commit.
Reading a working tree after a pull could mix a service definition from one
revision with secrets or configs from another. History preserves the Compose
path together with its revision, even if a later commit moves the file.

[Repository input](../../internal/compose/interpolation_test.go) must never
read environment variables from the controller. Resolving a bare key or
expanding a placeholder could expose a controller credential to a workload
and make the same revision produce different results across controllers.

See the [dispatch tests](../../internal/modules/gitops/controller/syncrun/runner_test.go),
[queue tests](../../internal/modules/gitops/controller/stackqueue/queue_test.go)
and [revision and path tests](../../internal/modules/gitops/controller/stackloop/preparation/preparer_load_test.go).

## Separate target selection from stack membership

GitOps prepares effective service definitions and selects pending services.
Deployments keeps the full desired stack for history and pruning, but limits
application to the selected services and their dependencies. Using the
target list for pruning would delete unchanged services. Paused names also
protect live services that have disappeared from Git.

An absent target list on a legacy attempt means the whole stack. An explicitly
empty list permits cleanup without applying services. Preserve that distinction
through persistence and recovery. The [target selection tests](../../internal/modules/deployments/controller/targets_test.go)
cover both forms and partial success.

[Release descriptors](../release-management.md) accompany the snapshot for
history and replay. Keep them out of the comparison that selects services.
Release Management and Notifications use the event's target scope and that
deployment's snapshot. Neither can assume the other subscriber has run.

## Share one application contract

GitOps owns preparation policy. Deployments owns final service specifications,
resource resolution, Init Jobs and rollout verification. The [converter](../../internal/modules/deployments/deployer/converter/converter.go)
validates local options before resource creation and resolves exact resource
identities after reconciliation. Falling back to an older rotated name could
attach the wrong secret. Keep credentials and file payloads out of the
resulting service specifications.

Stack execution and single-service repair use the same prepared values and
conversion rules. Only stack execution runs Init Jobs. The [pipeline tests](../../internal/modules/deployments/deployer/pipeline_test.go)
cover phase ordering, literal source values and accepted updates still in
progress. The [compatibility tests](../../tools/compatibility/README.md)
document deliberate differences from Docker CLI.

## Preserve evidence across retries

Deployments records the attempt and target revisions before changing Swarm.
A failure can leave partial changes. Even a revert to the last successful
specification must remain eligible to run. Removing a service invalidates
its applied revision before pruning, so a later restoration cannot rely on
an obsolete success. See the [reconciliation tests](../../internal/modules/gitops/controller/stackloop/target_services_test.go).

An accepted update can still be rolling out. A retry must verify unresolved
targets even when their specifications already match. Historical failures
on unrelated services cannot decide the outcome. For [externally managed
replicas](../drift.md#replica-ownership-during-deployments), repeating a
write can start an unscheduled execution. Recheck live ownership and task
state after conflicts. Verify acceptance of the requested specification
against a fresh observation and attribute failures to the correct execution.
See the [rollout tests](../../internal/modules/deployments/deployer/waiter/affected_test.go)
and [external execution tests](../../internal/modules/deployments/deployer/waiter/specification_test.go).

Terminal status, successful application records, any new comparison baseline
and [completion publication](event-bus-outbox-schema.md) commit together.
Advance the full-stack baseline only when every desired service is covered
by confirmed success or the previous baseline. Otherwise a partial deployment
could hide an unapplied change. Replaying a completion uses the attempt's
captured revisions, even if GitOps has since advanced. See the
[completion tests](../../internal/modules/deployments/controller/completion_test.go)
and [GitOps projection](../../internal/modules/gitops/deployment/projection.go).
