# SQLite storage and recovery

swarm-deploy creates `.swarm-deploy/` beside its runtime configuration file.
Keep this directory and the SQLite files on persistent local storage.
Before changing versions or storage paths, [back up the databases](#consistent-backup-and-incident-evidence)
and verify that the replacement task will mount the same data.

## Database configuration

The primary database defaults to `.swarm-deploy/swarm-deploy.sqlite`. Set
`database.default.dsn` to choose another file. The assistant uses the primary
file by default. To place assistant data in a separate file, set
`database.assistant.dsn`.

```yaml
database:
  assistant:
    dsn: .swarm-deploy/assistant.sqlite
```

Each configured DSN is a persistent SQLite file path. Relative paths resolve
from the directory containing the runtime configuration. Swarm Deploy uses the
assistant DSN only when `assistant.enabled` is true. Path changes take effect
after a restart.

The primary file holds deployment history, GitOps state, the service
catalog, alerts, events and notification deliveries. Chat history, artifacts,
postmortems and the search cache use the selected assistant file.

## Assistant storage failures

When swarm-deploy cannot open or migrate a dedicated assistant file, or cannot
read its embedding tables at startup, GitOps and Deployments continue running.
The assistant stays unavailable until the next restart. It never switches to
the main file automatically.

- The assistant API returns HTTP 503 with `error_code` set to
  `assistant_storage_unavailable`. The UI shows a storage error.
- `/healthz` stays healthy. For an enabled assistant, monitor
  `swarm_deploy_assistant_available`. It reports the startup result, with
  `0` for unavailable and `1` for available. A later request failure does
  not change it.
- Check the startup error, repair access to the configured file or restore it
  from backup, then restart swarm-deploy. Verify the mount first. A missing
  file in a writable directory creates an empty database.

After recovery the assistant can fall back to lexical search while a stale
cache is rebuilt on the next catalog change. See [service search](../assistant/configuration.md#service-search-and-rag).

Invalid configuration, primary database errors and failures to migrate the
shared file still stop startup. With `assistant.enabled: false`, swarm-deploy
skips the dedicated file and omits the availability metric.

## Schema lifecycle

swarm-deploy applies pending migrations at startup. A new database starts
with empty history and no successful deployment to compare against. Check
the mount before allowing a fresh controller to reconcile existing stacks.
[Init Jobs](../init-deploy-jobs.md) may run again.

### Change the assistant file

**Changing the path does not move your data.** A separate file must be
empty or have an existing assistant migration history. Selecting an empty
file starts with empty chats, artifacts and cache. Removing
`database.assistant.dsn` resumes using the assistant data in the primary
file. To preserve history across a move, plan an offline migration and
keep the originals until you have verified the result.

### Upgrade an older installation

If you are upgrading from a version before v0.14.0, keep the old JSON
files as an archive. swarm-deploy neither imports nor deletes them.
It cannot reconstruct deployment history from live Swarm services.

Older deployments can lack individual attempts and Init Job logs.
See [upgrading from whole-stack history](../reconciler.md#upgrade-from-whole-stack-history)
for when services may be applied again.

### Roll back an upgrade

Stop the newer controller. Before reusing the upgraded database, check
the release notes for the two versions. [v0.14.2](https://github.com/swarm-deploy/swarm-deploy/releases/tag/v0.14.2)
supports rolling back to v0.14.1 with the same database. This guarantee
does not extend to later migrations.

Schema downgrades are unsupported. **Restoring a backup discards changes
made since that backup.** If compatibility is unconfirmed, preserve the
current files and restore the verified pre-upgrade backup, including any
separate assistant database, before starting the older version.

## Consistent backup and incident evidence

A live `.sqlite` file can be missing committed data still in its matching
`-wal` file. Use SQLite's online backup API. With the `sqlite3` CLI, substitute
the actual source and backup paths in these commands.

```shell
sqlite3 -readonly /path/to/data/swarm-deploy.sqlite ".backup '/safe/path/swarm-deploy-before-upgrade.sqlite'"
sqlite3 -readonly /safe/path/swarm-deploy-before-upgrade.sqlite "PRAGMA integrity_check;"
```

Check that the backup command succeeds and the integrity check prints `ok`.
Repeat both steps for a separate assistant file in the same maintenance window.

If an online backup is unavailable, stop the process cleanly and copy the database together with any `-wal` and `-shm`
files as one set before it is restarted. Retain the original files unchanged. Run diagnostic queries against the backup,
or open the live database using `mode=ro` and immediately enable `PRAGMA query_only=ON`.

Before restarting a controller with a stuck deployment, preserve the
backup and capture the following evidence. A pending completion may be
lost on restart.

- The affected deployment and attempts from `GET /api/v1/deployments/{id}`,
  including IDs, status, timestamps, stage and error code.
- The stack name, Git revision, last sync error and controller logs.
- Current and previous Swarm task IDs, node IDs, states, timestamps and
  relevant logs. Store them securely, especially raw Init Job output.

Use the deployment ID to open the record in the UI. Keep the attempt ID
as well to distinguish retries of the same deployment.

## Controller ownership and recovery

Run **one replica on one manager**. During a `start-first` update both
tasks need access to the same SQLite database and the same lock file,
`.swarm-deploy/swarm-deploy-controller.lock`. Changing the database path
leaves the lock in this directory.
See the [recommended placement and update settings](../../README.md#recommended-swarm-update-configuration).
Separate local volumes on different nodes cannot coordinate ownership.
A network filesystem is unsupported for SQLite WAL.

Controllers before v0.14.0 have no lock. When upgrading from one of
these versions, use `stop-first` once or confirm the old task has stopped
before starting the new one. Later updates can use `start-first`.

The replacement task can serve the UI and health checks while waiting for
the old task to finish. Once it owns the lock, it marks abandoned running
attempts `interrupted` before reconciling. Check [deployment history](../reconciler.md#read-deployment-history)
and the [retry policy](../reconciler.md#retry-a-deployment). If recovery
fails, preserve the database and diagnostics. Do not edit records by hand.

## First deployment

With no successful baseline, **Initial snapshot** shows the recorded target
configuration. Some of these resources may already exist in Swarm. For later
deployments, check the comparison basis before reading the added, changed
and removed fields. The previous attempt can differ from live state.

## Deployments and eventual consistency

A deployment can appear in history before the corresponding alert,
notification or catalog update. Check the deployment's own attempts for
the outcome. See [delivery guarantees](../architecture/event-bus-outbox-schema.md)
and [deployment execution guarantees](../architecture/deployment-execution.md)
for how these records stay consistent.
