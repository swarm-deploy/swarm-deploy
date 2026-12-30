# Init Deploy Jobs

Use `x-init-deploy-jobs` for work that must finish before an application
rollout, such as a database migration. Only services [selected for this
deployment](reconciler.md#service-revisions-and-targeted-execution) run
their jobs. A [self-heal repair](drift.md#self-heal-policy) skips them.

Jobs run one at a time in Compose service order, then list order. The first
failure stops the remaining jobs and prevents the application rollout.
**A retry can repeat jobs that already succeeded.** Make migrations safe
to run again.

This Compose fragment assumes the stack defines the `backend` network and
`db_password` secret.

```yaml
services:
  api:
    image: ghcr.io/company/api:v1.24.0
    networks:
      - backend
    secrets:
      - db_password
    x-init-deploy-jobs:
      - name: migrate
        image: ghcr.io/company/api:v1.24.0
        entrypoint: ["/bin/sh", "-c"]
        command: ["./bin/migrate up"]
        timeout: 5m
        environment:
          APP_ENV: production
```

Use lists for `entrypoint` and `command`. The job passes `command` as
arguments to the image entrypoint unless you override it with `entrypoint`.
Set the job's own `environment`. It does not inherit the service environment.

## Networks and files

The example uses `backend` and mounts `db_password` at
`/run/secrets/db_password`. By default a job joins the service's networks,
or the stack's default network when none are listed. Set the job's
`networks` to replace that selection.

A job inherits the service's configs and secrets and can declare additional
ones. Configs default to `/<alias>`. Relative secret targets resolve under
`/run/secrets/`. When both job and service mount the same source at the
same path, the job's `uid`, `gid` and `mode` win. Repeated declarations
within the job must agree on those settings.

If an older job expects a config at `/run/secrets/<alias>`, set `target`
explicitly. Short-form configs and configs without a target now both
mount at `/<alias>`.

## Timeouts

The default job timeout is `deployments.initJobs.maxDuration` (`10m`).
A positive `timeout` on a job replaces it for that job. All jobs share
a 15-minute deadline with deployment preparation, rollout, verification
and pruning. Increasing the job timeout cannot extend that deadline.
`deployments.pollInterval` defaults to `2s`.

During graceful shutdown, swarm-deploy allows up to 30 seconds from the
stop signal to remove temporary job services, including those from jobs
that finish during shutdown. If cleanup times out, check Docker Swarm for
remaining job services. The cleanup queue is held in memory.

## Inspect a failure

Open the deployment, find the failed attempt and choose **View logs** for
the job. Jobs appear in execution order. If the job could not start, check
the attempt diagnostic for image, registry or resource errors.

**Logs can contain credentials.** Users with access to deployment details
can request up to the last 64 KiB of original, unfiltered output. The UI
indicates truncated or unavailable logs. Failure diagnostics can contain
a shorter, masked excerpt. Missing logs do not change the job outcome.

After fixing the cause, [retry the deployment](reconciler.md#retry-a-deployment)
and verify that the job succeeded before checking the application rollout.
