# Reconciliation

A sync checks the configured stacks against Git. A new commit can change one
service, several services or none at all. To see what actually ran, open
**Deployments** and inspect the attempts for the stack.

## When Git changes reach Swarm

Commit the stack definitions, [Compose files](compose-converter.md) and their
referenced files to the tracked branch. Choose how swarm-deploy fetches changes
with `gitops.sync.mode` in the runtime configuration.

| Mode | When the controller pulls from Git |
| --- | --- |
| `pull` | At startup, on manual sync and on a schedule. The webhook listener must be disabled. |
| `webhook` | At startup, on manual sync and on an authenticated [webhook](webhooks.md). Configure webhook authentication. |
| `hybrid` (default) | As in `pull`, plus webhooks if you set `gitops.sync.webhook.enabled: true`. |

A scheduled poll starts a sync when it finds a new revision. Between pulls,
swarm-deploy also reconciles the local revision to check for drift and retry
eligible failures. This periodic check works in all three modes.

| Runtime setting | Default | What it controls |
| --- | --- | --- |
| `gitops.git.branch` | `main` | Branch to track |
| `gitops.git.pull.interval` | `30s` | Time between scheduled Git polls |
| `gitops.git.pull.timeout` | `2m` | Time allowed for a pull, including the wait for local repository access |
| `gitops.sync.interval` | `1m` | Time between checks of the local revision |
| `gitops.sync.parallelism` | `1` | Maximum number of stacks processed at once |
| `deployments.pollInterval` | `2s` | Time between checks of Init Jobs and service rollouts |

Restart swarm-deploy after changing these settings. Stack and [shared network
definitions](networks.md) in Git are reloaded during sync.

Each stack uses one commit throughout a run. A slow rollout can delay other
stacks at the default parallelism. Increase it for independent stacks. Two
operations on the same stack never overlap. If several revisions arrive while
a stack is busy, the running operation finishes and only the latest pending
revision waits. Intermediate commits can therefore be absent from history.

Removing or renaming a stack in Git leaves its Swarm resources in place.
[Event History](event-history.md) records `StackOrphaned` once for the old
name when GitOps accepts the change. If GitOps cannot record the event,
the sync fails and the previous configuration stays in effect. Restoring
the name and removing it again produces another event. The first successful
configuration reload after upgrade establishes a baseline, as does switching
the repository, branch or stack file.
You can [route the event](notifications.md#template-api) to Telegram or a webhook.

## Service revisions and targeted execution

Suppose `api` and `worker` are up to date in the same stack. Changing
the `api` image selects just `api` and its [Init Jobs](init-deploy-jobs.md)
for deployment. Changing a shared config can select both services.

| Change | Effect on the next sync |
| --- | --- |
| Add a service or change its effective configuration, Init Jobs or referenced files | Apply affected services that have no confirmed success for that configuration. |
| Reformat YAML or edit only [release metadata](release-management.md) | No new rollout for that change. |
| Move a tag such as `:latest` in the registry | The running image can stay unchanged even after an unrelated configuration edit. Commit a new tag or pin a new digest to roll out the image. |
| Change a live service manually | An unrelated commit leaves the edit in place. [Self-heal](drift.md#self-heal-policy) can reapply the service when it detects drift. |
| Remove a service from Compose | [Pruning](prune.md) can delete the live service. Restoring it in Git selects it again, even if it survived cleanup. |
| Revert a failed change to the last successful configuration | The service can run again because the failed attempt may have changed Swarm. |

The comparison includes [Downward variables](downward.md) and
[rotated config and secret names](secrets-rotation.md). Changing an immutable
config or secret file can select the service while Docker still uses the old
object. Enable rotation to deliver new contents.

## Pause Sync policy

Use a pause before making a temporary change in Swarm. **Operations already
in progress continue.** Check the current deployment first.

1. In **Overview**, choose **Pause** on the stack card. On a phone, press
   and hold the card, then choose **Pause sync**. For a single service,
   open its page and choose **Pause sync**.
2. Select 1, 2, 4 or 24 hours, or **No expiration**, then confirm.
3. Check the pause on the stack or service. A paused service keeps running.
   GitOps skips its updates, Init Jobs, drift checks, self-heal, registry
   credential refresh and pruning. Other services can still deploy.

Stack and service pauses survive restarts. A service stays paused while either
pause is active. **Resume stack sync** leaves individual pauses in place.
Removing a service pause leaves any stack pause in place. The pause indicator
is separate from `Synced` and `OutOfSync`.

**Before resuming**, check the latest Compose file. At the next reconciliation
swarm-deploy can apply pending changes or prune a service removed from Git.
Expiry is recorded in [Event History](event-history.md) during a sync.

For automation, use the [Pause Sync API](../api/gitops.yaml). Send a `PUT`
with `expires_at` set to a future timestamp with a time zone or to `null` for
no expiration. Send `DELETE` to remove that scope's pause.

| Scope | Write path | Check effective state with GET |
| --- | --- | --- |
| Stack | `/api/v1/stacks/{stack}/sync-pause` | `/api/v1/stacks/{stack}/sync-pauses` |
| Service | `/api/v1/stacks/{stack}/services/{service}/sync-pause` | Same path, check `effective_paused` and `effective_source` |

## Diagnose a failed sync

1. Check **Overview** for the latest pull, webhook and dispatched revision.
   If the expected commit is missing, check Git access, the branch, stack
   definitions and [managed networks](networks.md).
2. Open the stack and check its last error and alerts. A Compose loading or
   [image policy](image-policy.md) error can stop work before a deployment
   exists. Fix the input in Git.
3. If there is a deployment, open its latest attempt. Check the failed stage,
   [Init Job logs](init-deploy-jobs.md#inspect-a-failure) and the affected
   service's tasks in [Realtime](services.md#inspect-live-tasks). With the
   assistant, you can also ask for a [deployment timeline](deployment-timeline.md).

| Attempt result | What to do |
| --- | --- |
| `init_failed` | Inspect the failed job before rerunning it. A nonzero exit code alone does not trigger an automatic retry. Earlier jobs may have completed. |
| `apply_failed` | Check the named service, resource ownership and [external replica controller](drift.md#replica-ownership-during-deployments). Other services may already have changed. |
| `convergence_failed` | Inspect the rollout and the failing task. Check whether Swarm can still restart the task before retrying manually. |
| `verification_unknown` or `process_interrupted` | Check live state. The controller could not confirm the outcome and can retry automatically. |
| `prune_failed` | Check which orphaned services remain. A retry runs cleanup alone if it has no services to apply. |

### Repeated startup failures

A rollout can fail with `convergence_failed` before the usual 10-minute timeout.
Within one attempt, swarm-deploy starts a 30-second timer when it first sees a
failed, rejected or orphaned task for a replica slot or eligible global node.
It needs distinct failed task IDs from the same rollout and slot or node.
A new failure counts even if Swarm has already created a replacement. A global
task waiting in `ready` during a restart delay still needs to start, even if
Swarm reports zero desired tasks.

A slow image pull, an old failure behind a preparing task or an incomplete check
cannot trigger early failure on its own. A running or completed replacement
resets the timer. Check the task diagnostics for the cause. The failed attempt
leaves the last successful deployment unchanged and unverified services still
need verification.

### Retry a deployment

After repeated startup failures, automatic retries check the same tasks and
their replacements without resetting Swarm's restart policy. If Swarm pauses
the update or exhausts its restarts, automatic retries stop. Fix the cause
and commit a change or use **Sync now** to start a new task generation for
a failed service.

Temporary failures and interruptions become eligible for retry after one
minute. The delay doubles after each failed attempt up to one hour, survives
restarts and has no attempt limit. Reconciliation checks eligibility, so the
next attempt may start later. Waiting alone does not create an attempt
or increase the occurrence count of a `SyncFailed` alert.

While a failed or interrupted deployment waits for an automatic or manual
retry, swarm-deploy postpones pruning orphaned services in that stack.
Self-heal skips the attempt's targets after an Init Job or apply failure.
If rollout verification failed, self-heal skips services whose rollout
is still unconfirmed. Drift checks and self-heal can continue for other
services according to their policies.

**Sync now** on **Overview** pulls Git and requests reconciliation for all
configured stacks. It bypasses the retry delay for failed or interrupted
deployments. Review outstanding failures first. Retrying can rerun Init Jobs
and restart failed rollouts. It does not force a redeploy of healthy,
unchanged services or override Pause Sync.

A retry of the same failed deployment adds an attempt. A different effective
configuration starts a new deployment with its own retry schedule. A successful
deployment keeps its status even if a previously paused service needs a separate
deployment at the same commit.

## Read deployment history

The service's **Deployments** section and the `service_name` filter on
`GET /api/v1/deployments` show deployments where at least one attempt
targeted that service. The stack snapshot can also contain unchanged
services. The service entry reflects the latest attempt that included it.
Older whole-stack deployments count for every service in their snapshot.

In the service's **Deployments** section, click the shortened image digest
to view and copy its full SHA-256 value.

The digest appears only when a deployment succeeds and swarm-deploy confirms
the same digest across all verified running replicas. Older deployments may
have no recorded digest.

The service history API distinguishes the GitOps commit (`commit`), the
optional [application revision](release-management.md) (`application_revision`)
and the verified image (`image_digest`).

A successful deployment confirms the required rollout checks for that attempt.
It can skip verification when no rollout needs checking. For [externally
managed replicas](drift.md#replica-ownership-during-deployments), it can
confirm only that Swarm accepted the specification. Check current health
separately. A later drift check can still raise a synchronization alert.

### Upgrade from whole-stack history

When the current configuration matches the last successful whole-stack
snapshot, swarm-deploy reuses that success where possible. A service with
multiple mounts of the same kind (volumes, secrets or configs), including
in Init Jobs, may deploy once to confirm mount order. If the prepared stack
has changed, the first deployment can apply every service. Plan for Init Jobs
to run again, even when the Git commit has stayed the same.

## Monitor sync and rollout separately

`POST /api/v1/sync` returns HTTP 202. Check `queued` to see whether the
request was accepted. In `GET /api/v1/stacks`, inspect the following fields.

| Field | What it confirms |
| --- | --- |
| `sync.last_poll` | Last recorded pull in `pull` or `hybrid` mode, including startup, webhook and manual pulls. Results are `updated`, `no_change` or `error`. |
| `sync.last_webhook` | Latest retained [webhook receipt](webhooks.md#delivery-result) when enabled. |
| `sync.last_revision` | Last commit dispatched for stack processing. A failure before dispatch leaves the previous revision here. |

An enabled source with no recorded result appears as an empty object. An
unknown revision is omitted. A pull can succeed even if its status could
not be saved. Check the stack's `last_error` and [deployment attempts](../api/deployments.yaml)
to verify the outcome.

For Prometheus, monitor increases in
`swarm_deploy_sync_stack_operations_total{operation="reconcile",result="error"}`.
Replace alerts on `swarm_deploy_sync_runs_total{result="partial_error"}`.
The sync run measures dispatch and no longer emits `partial_error`.
Use `swarm_deploy_sync_stack_queue_pending`, `swarm_deploy_sync_stack_queue_running`
and `swarm_deploy_sync_stack_operation_duration_seconds` to investigate delays.
