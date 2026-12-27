# Storage on Swarm nodes

Configure `cluster.journal.endpoint` and use a Node Journal server exposing
`swarm_deploy.nodejournal.metrics.v1.StorageProfileService` with
`resource_metrics.enabled: true`. Enable `NODE_AGENT_STORAGE_ENABLED=true`
on each node. The agent needs its local Docker Unix socket, `/proc:/host/proc:ro`
and `/:/host/root:ro,rslave` for the default host paths. See the
[node-agent setup](https://github.com/swarm-deploy/node-agent#storage)
and [test environment](../testenv/README.md#enable-storage-on-the-dedicated-test-node).

Open **Cluster → Storage** to see available space, read-only filesystems and
the estimated time until a filesystem fills. Follow a node link to inspect its
filesystems and volumes. Expand the inode and volume summary for inode counts
and the volume breakdown. Filter the volume table by mount point or choose
**Filesystem unknown** to find volumes without a confirmed binding.

Select a volume from either page to see its history and consumers. Use the
node ID and volume name together. Two nodes can have different local volumes
with the same name.

## Check coverage before comparing totals

Filesystem and volume inventories arrive independently. A missing snapshot
means the journal has no complete report of that type. A report older than
15 minutes is stale. Details retain the last observations, while totals include
only fresh snapshots. Compare each coverage count with the current Swarm
membership. A recently removed node can still have fresh observations in the
journal and contribute to the totals. Shared pool capacity can be excluded
when adding dataset capacities would count the same space more than once.
Inspect individual datasets on the node.

The filesystem forecast uses the seven-day trend of used space. It needs at
least three days of observations and growth above 1 MiB per day. A fresh
filesystem with no available space shows zero days remaining. Read-only state
reflects the host mount. The volume breakdown is an estimate. Missing bindings,
unknown sizes, stale snapshots or inconsistent totals can prevent a breakdown.

Volume sizes count allocated bytes. A zero is a measured value. An absent size
means no successful measurement is available. Expand **Details** in the volume
profile to compare snapshot times with the last successful measurement.
A timeout or error can leave the last successful
size visible. The total includes only measured volumes. Recreating a volume
with a different Docker creation time starts a new history.

## Check attachments and placement

The cluster table filters by node, stack, service and attachment status. Stack and
service must match the same container attachment. A volume can have several
mount paths. **No attachments** means the last inventory found no local
container mounts. A service scaled to zero may still reference the volume name.
Check its specification and data ownership before making any changes.

The profile lists specification references by name separately from observed
mounts. For each reference, the placement recommendation checks all current
Swarm constraints against the nodes. Multiple matches mean a task could move
to a different local volume. A single match identifies whether the observed
node satisfies the constraints. Zero matches indicate a placement problem.
Stale inventory and unavailable placement information leave the assessment
unknown. Matching constraints alone cannot guarantee scheduling.

## Read the API

All requests use the regular web authentication and base path.

| GET path | Result |
| --- | --- |
| `/api/v1/swarm/storage` | Fresh totals, expected nodes and coverage by snapshot type |
| `/api/v1/swarm/nodes/{node}/storage` | Last filesystems and volumes on one node |
| `/api/v1/swarm/storage/volumes` | One row per node and volume, largest known sizes first |
| `/api/v1/swarm/nodes/{node}/storage/volumes/{volume}` | Current instance, parent filesystem, references and history |

Use `node_id`, `stack_name`, `service_name`, `status` and `limit` to filter and
limit the cluster list. Status accepts `IN_USE`, `ATTACHED_STOPPED` or `UNUSED`.
The profile accepts `lookback_days` from 1 to 90, defaulting to 7. Windows longer
than 14 days use daily buckets. A missing volume returns HTTP 404. A disabled,
unavailable or older journal returns HTTP 503 for Storage. Check the endpoint,
journal read mode and agent logs if no observations appear. Other journal
operations use their own availability checks.
