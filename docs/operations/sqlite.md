# SQLite storage cutover

SQLite is the only supported persistent application store. This is an
intentional breaking change: data from the previous JSON repositories is not migrated.

At startup, swarm-deploy opens the primary SQLite file and applies the
application's Goose migrations. When the assistant is enabled, it then applies
the assistant migrations to the selected file before initializing the module.

## Database configuration

The primary database defaults to `<dataDir>/swarm-deploy.sqlite`. Set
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

The main database owns the Outbox, Event History, Deployments and Attempts,
GitOps state, Resources, Alerts, Notifications, Recommendations, and Release
Management. The assistant uses its selected file for chats, turns, artifacts,
postmortems, and the RAG cache. `ServiceCatalogUpdated` is published through the
main Outbox. The RAG subscriber reads the catalog through the Resources module
and writes the index to the assistant's file.

A shared file uses one writer pool and one reader pool. Separate files have
independent pools. The controller lock lives in the working `dataDir`.

It does not inspect, parse, import, update or delete old files such as
`controller.state.json`, `event-history.json`, `alerts.state.json`,
`recommendations.state.json`, `nodes.json`, `services.json`,
`secrets.state.json` or `assistant/chats/*.json`. Those files may be retained as
an operator-owned archive.

A clean SQLite database therefore starts with empty Events, Alerts,
Recommendations, Assistant history, resource projections and Deployment history.
No previous Deployment or successful desired baseline is reconstructed from JSON or
from the current Docker Swarm state.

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

The main Outbox acknowledges `assistant-rag-index` deliveries while the
assistant is unavailable. On restart, the assistant checks the cache against
the current catalog without calling the embedding provider. With a stale or
incomplete cache it uses lexical search. The next `ServiceCatalogUpdated`
event reconciles all stacks, reuses valid embeddings and removes obsolete
entries. Subsequent updates resume normal per-stack processing.

Invalid configuration, primary database errors and failures to migrate the
shared file still stop startup. With `assistant.enabled: false`, swarm-deploy
skips the dedicated file and omits the availability metric.

## Schema lifecycle

The complete initial default schema is in `migrations/sqlite/0001_initial.sql`. Goose applies it on a new database and records
version 1 in `goose_db_version`. Restarting with an existing database preserves
its state and applies only pending future migrations. This squashed baseline does not
upgrade databases that stopped at an older schema version; migrate those databases
through the previous release before deploying this one.

Assistant schema changes use `migrations/assistant` and the
`assistant_goose_db_version` table. In a shared file, the assistant baseline adopts
the tables created by the application migrations. A separate file must be empty
or have an existing assistant migration history. Goose applies future assistant
migrations from the same directory in either mode.

Back up the main file and any separate assistant file before rollout.

Each file keeps its own data. Selecting a new empty file starts with empty
assistant history, artifacts, and cache. Retrieval falls back to lexical search
until catalog updates rebuild the cache. To move existing assistant data between
files, use an offline migration. Removing `database.assistant.dsn` resumes using
the assistant data in the main file.

Migration `0002_deployment_attempts.sql` is forward-only and strictly additive. It
only creates `deployment_attempts` and its indexes; it does not alter or backfill
existing tables. Historical Deployments therefore have no Attempts. The application
reads them from the original Deployment fields, derives supersession from newer
Deployments in the same stack, and starts numbering newly executed retries at one.
Legacy `running` Deployments receive an Attempt only when the new controller recovers
and interrupts that in-flight execution.

Application rollback across this migration is supported: stop the newer task and
run the older binary against the same additive schema. The older binary ignores the
new table and continues reading and writing `deployments`; records it creates remain
readable by the new binary without synthetic historical Attempts. Schema downgrade is
intentionally unsupported. Do not run Goose down or remove Attempt history. Restore
a pre-upgrade backup only when a true database rollback is unavoidable, accepting
that all data committed after that backup will be absent.

Migration `0004_deployment_init_jobs.sql` adds `deployment_init_jobs`. Each row is
owned by one Deployment Attempt and is removed automatically through the existing
foreign-key cascades when that Attempt or its parent Deployment is deleted. Logs are
nullable so an unavailable Docker stream remains distinct from successfully
collected empty output. Existing databases and historical Attempts require no
backfill; they simply have no Init Job execution rows. The migration is additive,
and older application versions ignore the new table.

## Connections and concurrent access

The SQLite adapter uses one writer connection and a separate read-only pool of up to
four connections. `WithinTransaction` and standalone `Exec` calls share the writer.
Concurrent writes wait for that connection through `database/sql`, respecting context
cancellation and deadlines, instead of competing for SQLite's write lock inside the process.

`Get` and `Select` outside a transaction use the read-only pool. WAL lets these readers
observe committed state while a writer is active. All queries inside a transaction use
that transaction's connection, including reads; nested `WithinTransaction` calls join it.
Queries that write and return rows must run inside `WithinTransaction`.

Write transactions still use `BEGIN IMMEDIATE`. The five-second SQLite busy timeout
remains configured for locks held by other connections or processes. This does not
remove the need to keep transactions short: queued writers still wait for a long-running
transaction and may reach their own context deadline. The pools are owned by one storage
instance; opening another instance for the same file does not share its writer queue.

## Consistent backup and incident evidence

Do not copy only a `.sqlite` file while the application is running: committed data may still be in
its matching `-wal` file. Prefer SQLite's online backup API, for example from a host with `sqlite3`:

```shell
sqlite3 /path/to/data/swarm-deploy.sqlite ".backup '/safe/path/swarm-deploy-before-upgrade.sqlite'"
sqlite3 /safe/path/swarm-deploy-before-upgrade.sqlite "PRAGMA integrity_check;"
```

Repeat the online backup and integrity check for the assistant file when it is
separate. Keep the two backups from the same maintenance window.

If an online backup is unavailable, stop the process cleanly and copy the database together with any `-wal` and `-shm`
files as one set before it is restarted. Retain the original files unchanged. Run diagnostic queries against the backup,
or open the live database using `mode=ro` and immediately enable `PRAGMA query_only=ON`.

Before restarting a controller with a stuck deployment, capture the following read-only evidence because the pending
completion itself is process memory and disappears with the process:

- current and previous Swarm task/container IDs, node IDs, start times, desired/current states, and application logs;
- `/api/v1/deployments` plus `/api/v1/deployments/{id}` for every relevant Deployment ID and its nested Attempts;
- the controller runtime sync reason, revision, result, and full recovery error;
- `deployments` rows plus `deployment_attempts`, including statuses, phases, timestamps, commit, error codes,
  Deployment/Attempt IDs, and the `details_payload` needed to diagnose each execution;
- `desired_snapshots`, matching `outbox_events`/`outbox_deliveries`, and the current Git revision/digest;
- the consistent SQLite backup and its integrity-check result.

Do not confuse the Deployment ID used by UI routes with the Attempt ID retained for completion recovery. Correlate both IDs,
commit, timestamps, logs, and persisted status.

## Controller ownership and recovery

The deployment controller holds `swarm-deploy-controller.lock` in the working `dataDir` for its entire active
lifetime. A second `start-first` task may serve health/UI traffic, but it cannot reconcile, apply, or interrupt a
deployment until it owns that lock. Clean shutdown keeps the lock while an in-flight reconciliation gets a bounded
grace period. Process exit closes the descriptor automatically; the next owner then atomically marks genuine orphaned
`running` attempts `interrupted` exactly once before its startup reconciliation.

This mechanism requires one replica pinned to one manager and the same node-local `dataDir` volume for overlapping
old/new tasks. Label exactly one manager (for example `swarm-deploy.data=true`) and constrain the service to that label.
SQLite WAL on a multi-host/network filesystem and replicas with separate local volumes are unsupported. During the
first upgrade from a version without this lock, capture the evidence and backup above, then use a one-time `stop-first`
update or otherwise prove the old task has stopped; later upgrades can use `start-first` safely.

On restart, the lock owner marks genuinely orphaned `running` Attempts
`interrupted` before reconciliation. Already-terminal rows remain unchanged. A
retry receives a new Attempt ID under the same unchanged Deployment; only a successful Attempt advances the desired
baseline. If recovery fails, preserve the database and diagnostic evidence rather
than editing deployment or Goose rows by hand.

## First deployment

The first real apply attempt has `comparison_basis=none` because no successful
desired snapshot exists. The UI presents this as **Initial Deployment Snapshot** and
shows the safe recorded target configuration without claiming that every field or
resource was newly created in Swarm. Successful execution verifies the applicable rollout targets, but does not
prove continuous service health or convergence of unrelated unchanged services.

Later Deployments with a trustworthy comparison basis show the normal structured
`added` / `changed` / `removed` semantic diff.

## Deployments and eventual consistency

Deployment completion and its Outbox publication commit atomically. Event History,
Alerts, Recommendations and other subscribers process that publication later in
separate transactions. A successful Deployment means the apply pipeline completed, including waiting
for convergence of the affected services when required. A no-op without service
mutations or active updates is not a health check; externally managed replicated
services can be verified for specification acceptance rather than task health.
Deployment success does not guarantee continued health after completion or
convergence of unrelated unchanged services.
