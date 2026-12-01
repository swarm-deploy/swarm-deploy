# SQLite storage cutover

SQLite is the only supported persistent application store. This is an
intentional breaking change: data from the previous JSON repositories is not migrated.

At startup, swarm-deploy:

1. creates or opens the configured default SQLite file (or `<dataDir>/swarm-deploy.sqlite` when `database` is absent);
2. opens the assistant SQLite file when it is different from the default file;
3. applies the default and assistant Goose migration streams;
4. initializes modules and workers against those databases.

## Database configuration

Omit `database` to preserve the original behavior. Both roles then use
`<dataDir>/swarm-deploy.sqlite`:

```yaml
# database is absent
```

The short form assigns one file to both roles:

```yaml
database:
  dsn: /data/swarm-deploy.sqlite
```

Its equivalent named form is:

```yaml
database:
  default:
    dsn: /data/swarm-deploy.sqlite
```

When `database.assistant` is omitted, it inherits `database.default`. To use a
separate assistant file:

```yaml
database:
  default:
    dsn: /data/swarm-deploy.sqlite
  assistant:
    dsn: /data/swarm-deploy-assistant.sqlite
```

Relative paths are resolved from the directory containing the runtime config.
Each `dsn` must be a non-empty SQLite file path; directories and SQLite URIs are
not accepted. The short and named forms cannot be combined, and the named form
requires `default`. Database settings are read only at startup and require a
restart to change.

The default database owns the Outbox and Event History, Deployments and Attempts,
GitOps state, Resources, Alerts, Notifications, Recommendations, Release
Management, and all other non-assistant projections. The assistant database owns
only `assistant_chats`, `assistant_turns`, `assistant_rag_embeddings`, and
`assistant_rag_metadata`. `ServiceCatalogUpdated` remains in the default database's
Outbox; the assistant RAG subscriber reads the Resources catalog through its module
interface and persists the resulting index in the assistant database.

If the normalized paths identify the same file, swarm-deploy opens one storage
instance with one writer pool and one reader pool. If they differ, each file gets
independent pools. The controller lock always remains in the working `dataDir`; a
custom assistant path does not change lock ownership or lifetime.

It does not inspect, parse, import, update or delete old files such as
`controller.state.json`, `event-history.json`, `alerts.state.json`,
`recommendations.state.json`, `nodes.json`, `services.json`,
`secrets.state.json` or `assistant/chats/*.json`. Those files may be retained as
an operator-owned archive.

A clean SQLite database therefore starts with empty Events, Alerts,
Recommendations, Assistant history, resource projections and Deployment history.
No previous Deployment or successful desired baseline is reconstructed from JSON or
from the current Docker Swarm state.

## Schema lifecycle

The complete initial default schema is in `migrations/sqlite/0001_initial.sql`. Goose applies it on a new database and records
version 1 in `goose_db_version`. Restarting with an existing database preserves
its state and applies only pending future migrations. This squashed baseline does not
upgrade databases that stopped at an older schema version; migrate those databases
through the previous release before deploying this one.

Assistant-owned schema changes use `migrations/assistant` and the separate
`assistant_goose_db_version` table. Its baseline creates the four current assistant
tables in a new assistant file and safely adopts compatible tables already created
by the default migration history in a shared file. Startup rejects an incompatible
existing assistant schema instead of recording it as compatible. The default
migrations run before the assistant stream. Future assistant schema changes must be
added only to the assistant stream.

Back up every configured SQLite file before rollout. In split mode, a backup is
complete only when it contains both the default and assistant files. Do not delete a SQLite database
or edit Goose migration history to bypass a startup failure.

Changing `database.assistant.dsn` does not copy, merge, or delete data. A new empty
assistant file starts with empty chat history and RAG cache and continues with lexical
fallback until catalog events populate the cache; startup does not call the embedding
API to rebuild it. Moving existing assistant data between files is a separate offline
operation. When switching to split mode, legacy assistant tables remain in the default
database for rollback compatibility but are no longer used. Switching back to a shared
file resumes using the assistant tables in that selected shared file; data from the
other file is not merged automatically.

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

Do not copy only a configured `.sqlite` file while the application is running: committed data may still be in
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
