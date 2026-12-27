# Deployment execution guarantees

[Reconciliation](../reconciler.md) can accept a new Git revision while
an earlier deployment is running. The following constraints keep retries,
history and cleanup consistent across that boundary.

## Keep a stack on one revision

GitOps serializes operations per stack. It replaces queued work only after
accepting the configuration and reconciling shared networks. A rejected
reload preserves the previous work. A failure after acceptance invalidates
queued work so that a removed or renamed stack cannot run against the new
configuration.

The queue keeps the latest pending revision, manual retry intent and
changed-stack priority. Waiting order within each priority survives
subsequent dispatches. If the desired revision returns to the one already
running, redundant work can disappear. A manual retry must still run.
Cleanup shares the same exclusion and uses the last valid dispatch.

Each operation reads Compose and referenced files at its captured commit.
Reading a working tree after a pull could mix a service definition from one
revision with secrets or configs from another. History preserves the Compose
path together with its revision, even if a later commit moves the file.

GitOps must never use the controller's environment to resolve values in
repository files. Resolving a bare key or expanding a placeholder could
expose a controller credential to a workload and make the same revision
produce different results across controllers.

## Correlate stack instances across deletion and recovery

GitOps records a UUID on first admission to `gitops_runtime.Stacks` before
preparation or dispatch. A present entry with an empty ID and old prepared
payloads identify the same legacy instance. The accepted source marker on
each entry fingerprints the repository identity, branch and stacks path.
A successful reload establishes missing markers without inferring removals
from stale runtime entries. Losing membership consumes that marker in the
transaction that opens the request and publishes its Outbox event.

Migration 0022 adds `gitops_stack_deletions` for open requests only. GitOps
revokes approvals for restored stacks immediately after configuration
reload. New requests wait for successful network reconciliation and queue
replacement. Confirmation checks the reviewed fingerprint against a fresh
inventory and saves exact IDs and ownership evidence. The runner compares
the confirmation counter at pull start and dispatch. A decision made during
a pull waits for another successful pull. Startup also requires a fresh pull.
After a failed pull, interval runs can still check drift and retry deployments
if local HEAD matches the last dispatch. They cannot dispatch deletions.

The regular stack queue schedules confirmed requests alongside deployments.
Each step collects inventory outside the reload lock, then checks the
accepted revision again. Inventory has a 30-second timeout. The lock covers
one Docker removal at a time with a 5-second timeout. A run has 15 minutes.
The first removal follows a durable start marker. Immediately before removing
a service or init job, GitOps inspects the approved ID again and checks the
name, ownership and prune policy. Missing targets count as
completed. Changed targets require review. Git and Docker calls run outside
SQL transactions. Deletion creates no Deployment or Attempt.

Closing a deletion or orphan request clears the active baseline, runtime
entry and pauses. For an orphan request, GitOps records retained service
IDs in the same runtime transaction. Both prune paths and future stack
deletions skip these IDs until the new instance applies the service.
The owning subscribers project catalog and recommendation
changes from terminal events. History survives. An interrupted removal
invalidates the instance on restoration, while cancellation before execution
preserves it. Deployments compares `Prepared.StackID` in `desired_payload`
before digest, retry and applied revision reuse. Completion projections
require an existing matching runtime instance. Instance identity stays out
of Compose, release identity and revision digests.

## Separate target selection from stack membership

GitOps prepares effective service definitions and selects pending services.
Deployments keeps the full desired stack for history and pruning, but limits
application to the selected services and their dependencies. Using the
target list for pruning would delete unchanged services. Paused names also
protect live services that have disappeared from Git.

An absent target list on a legacy attempt means the whole stack. An explicitly
empty list permits cleanup without applying services. Preserve that distinction
through persistence and recovery.

[Release descriptors](../release-management.md) accompany the snapshot for
history and replay. Keep them out of the comparison that selects services.
Release Management and Notifications use the event's target scope and that
deployment's snapshot. Neither can assume the other subscriber has run.

## Share one application contract

GitOps owns preparation policy. Deployments owns final service specifications,
resource resolution, Init Jobs and rollout verification. The converter
validates local options before resource creation and resolves exact resource
identities after reconciliation. Falling back to an older rotated name could
attach the wrong secret. Keep credentials and file payloads out of the
resulting service specifications.

Stack execution and single-service repair use the same prepared values and
conversion rules. Only stack execution runs Init Jobs. The
[compatibility tests](../../tools/compatibility/README.md) document
deliberate differences from Docker CLI.

## Preserve evidence across retries

Deployments records the attempt and target revisions before changing Swarm.
A failure can leave partial changes. Even a revert to the last successful
specification must remain eligible to run. Removing a service invalidates
its applied revision before pruning, so a later restoration cannot rely on
an obsolete success.

An accepted update can still be rolling out. A retry must verify unresolved
targets even when their specifications already match. Historical failures
on unrelated services cannot decide the outcome. For [externally managed
replicas](../drift.md#replica-ownership-during-deployments), repeating a
write can start an unscheduled execution. Recheck live ownership and task
state after conflicts. Verify acceptance of the requested specification
against a fresh observation and attribute failures to the correct execution.

Terminal status, successful application records, any new comparison baseline
and [completion publication](event-bus-outbox-schema.md) commit together.
Advance the full-stack baseline only when every desired service is covered
by confirmed success or the previous baseline. Otherwise a partial deployment
could hide an unapplied change. Replaying a completion uses the attempt's
captured revisions, even if GitOps has since advanced.
