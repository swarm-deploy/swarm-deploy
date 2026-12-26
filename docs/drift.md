# Drift detection

A service can be `OutOfSync` even while its tasks are running. Check for
pending Git changes, a failed deployment or a difference between the desired
and live service.

swarm-deploy checks whether a desired service is missing and whether a
replicated service has the explicitly configured `deploy.replicas` count.
It skips replica checks for native jobs and services with
[external replica ownership](#replica-ownership-during-deployments).
[Paused services](reconciler.md#pause-sync-policy) skip both drift checks.

`Synced` covers the checked fields. It cannot confirm application health,
image contents or the absence of manual edits to other fields. See
[what triggers a deployment](reconciler.md#service-revisions-and-targeted-execution).

## Self-heal policy

Drift detection stays active when automatic repair is off. To enable
self-heal for all stacks, add this fragment to the runtime configuration
and restart swarm-deploy. The global default is `false`.

```yaml
gitops:
  sync:
    policy:
      selfHeal: true
```

Override the global policy for one stack in `stacks.yaml`:

```yaml
stacks:
  - name: app
    composeFile: app.yaml
    sync:
      policy:
        selfHeal: false
```

Override the policy for one service with a Compose deploy label:

```yaml
services:
  api:
    image: registry.example.com/api:1.0.0
    deploy:
      replicas: 3
      labels:
        org.swarm-deploy.service.sync.policy.selfHeal: "false"
```

The service label takes precedence over `stacks[].sync.policy.selfHeal`, which takes
precedence over the global `gitops.sync.policy.selfHeal`. Accepted service-label values are
`true`, `1`, `yes`, `y`, `on`, `false`, `0`, `no`, `n`, and `off` (case-insensitive).
Whitespace is trimmed. Invalid boolean values are Compose validation errors.

Self-heal reapplies the affected service with its dependencies and skips
Init Jobs. It can overwrite manual changes to other fields of that service.
An unrelated deployment does not force an immediate repair. Check the
next reconciliation for the result.

After a repair, swarm-deploy checks live state again. If the service now
matches, it becomes `Synced` even if the update reported an error. Persistent
drift or a failed verification leaves it `OutOfSync`. Newly discovered drift
on another service is considered for repair at a later reconciliation.

## Replica drift policy and scheduled services

The service-level Compose deploy label
`org.swarm-deploy.service.sync.policy.selfHeal.replicas` controls **replica drift
detection**, independently of the `selfHeal` repair policy. It accepts the same boolean
values as the service-level `selfHeal` label.

The default (`true`) compares replicas for services with an explicit count
managed by swarm-deploy.
When `false`, desired and actual replica differences do not make the service
`OutOfSync` and do not generate replica drift events, alerts, or self-heal attempts.
Missing services are still detected. The same setting applies to the initial drift
analysis and the verification after self-heal.

## Replica ownership during deployments

`org.swarm-deploy.service.sync.policy.replicasManaged` is a service-level Compose
**deploy label**. It uses the same boolean parsing and validation as `selfHeal`.

| Policy | Default | Effect |
| --- | --- | --- |
| `selfHeal` | Inherits stack/global policy | Controls automatic repair. It does not disable normal deployments. |
| `selfHeal.replicas` | `true` | Controls replica drift detection only. It does not preserve replicas during normal deployments. |
| `replicasManaged` | `true` | swarm-deploy owns replica counts during deployment. `false` assigns ownership to an external controller and also excludes replica differences from drift detection, regardless of `selfHeal.replicas`. |

Only replicated services support `replicasManaged=false`. Global services,
`replicated-job` and `global-job` reject it. For a new replicated service
the initial count still comes from Compose. Set `replicas: 0` to avoid an
unscheduled first run. A missing service can still be recreated unless
you also disable self-heal.

For an existing service, swarm-deploy normally preserves the scheduler's
replica count and execution generation. Changes to service labels or rollout
policy can proceed during a run. A change that could recreate tasks, such
as a new image, must wait for a safe point.

| State at the time of the change | Result |
| --- | --- |
| A run is active or a requested task has yet to appear | The update is blocked to protect that run. |
| No active tasks and zero replicas | The update can proceed at zero replicas. |
| Nonzero replicas, `restart_policy.condition: none` and a confirmed finished task for every current slot | The update also sets replicas to zero so the job stays idle until its scheduler starts it. |
| Nonzero replicas with another restart policy | Coordinate an idle window with the scheduler and scale to zero before retrying. |

If an update is blocked, the attempt reports `apply_failed`. Independent
services may already have updated. When every block is temporary because
tasks are still active, swarm-deploy [retries automatically](reconciler.md#retry-a-deployment).
Otherwise arrange a safe window and choose **Sync now**. A retry does not
force a new external job execution.

For these services a successful deployment confirms that Swarm accepted
the requested configuration. Zero running tasks can be valid. Check the
scheduler's run history for the job result.

### Recommended swarm-cronjob configuration

External controllers such as `crazy-max/swarm-cronjob` change replicas and
`ForceUpdate` to execute scheduled jobs. For **replicated** scheduled services,
disable both self-healing and deployment replica ownership:

```yaml
services:
  scheduled-job:
    image: example/job:1.0.0
    deploy:
      replicas: 0
      restart_policy:
        condition: none
      labels:
        swarm.cronjob.enable: "true"
        swarm.cronjob.schedule: "0 * * * *"
        org.swarm-deploy.service.sync.policy.selfHeal: "false"
        org.swarm-deploy.service.sync.policy.replicasManaged: "false"
```

Setting `selfHeal.replicas=false` remains supported but is redundant when
`replicasManaged=false`. Using only `selfHeal=false` leaves replica drift reporting
and replica management during normal deployments enabled.

The “Disable self-healing for scheduled service” recommendation appears
when `swarm.cronjob.enable=true` is set in Compose deploy labels and effective
self-healing is enabled, or a **replicated** service still has replica management
enabled. It suggests only settings that need changing. For global scheduled
services it only recommends disabling self-heal and disappears once that policy
is disabled; it never recommends `replicasManaged=false` for global services.
Native Docker job modes alone do not trigger it.

## Events

Drift reconciliation emits state transitions, not attempts:

- `ServiceMissed` when a desired service is absent;
- `ServiceDrifted` when an existing service differs from desired state (currently replica count only);
- `ServiceDriftFixed` after live state is confirmed converged, whether repaired by
  self-heal, an external Docker change, or a normal deployment.

Repeated observation of the same unresolved episode does not emit another detection
event. A new episode after `ServiceDriftFixed` does. `ServiceDrifted` also includes the
drift `reason`. Failed self-heal does not have a separate public failure event.

## Service drift alert

Confirmed unresolved drift opens one `ServiceDrift` alert (`service_drift`) for resource
type `service` and resource ID `<stack>/<service>`. Repeated detections update the active
alert. `ServiceDriftFixed` resolves it. A drift repaired and verified in the same
reconciliation emits the detection and fixed history transitions but does not open a
transient alert. When swarm-deploy accepts a new desired state that removes one service,
it resolves that service's drift alert with `resource_removed`. Other services in
the stack keep their own alerts. Removing the stack resolves all its drift alerts.

An alert closed with `resource_removed` does not confirm that Docker deleted the
service. [Pruning](prune.md) can be disabled or paused. Existing GitOps sync
statuses alone do not create historical drift alerts.
