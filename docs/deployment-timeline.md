# Deployment timeline

Ask the [assistant](assistant/diagnostics.md#a-deployment-failed) to
reconstruct a rollout, for example **“For the last prod/api deployment,
did the migration finish before the first task failed?”**

Allow `deploy_timeline_get` in the [tool settings](assistant/configuration.md#tool-access).
It takes a `deployment_id`. Allow `deployment_list` too if the assistant
needs to find the ID. Set `cluster.journal.endpoint` to include Docker
events from Node Journal. Without it, the assistant can still use recorded
attempts, Init Jobs and available Git metadata.

## Read the sequence

- `commit_created` uses the Git author's timestamp. It can predate the
  controller's first observation of that commit.
- `attempt_started` lists the selected and skipped services. Compare
  attempt numbers to distinguish the initial rollout from a retry.
- Init Job and attempt results use their recorded finish times. Read
  [job logs](init-deploy-jobs.md#inspect-a-failure) separately.
- Service updates, task failures and container exits come from Node Journal.
  A match requires the same stack, a targeted service and a timestamp
  inside the attempt. A manual update can also match these conditions.

Events appear in source-time order. A stage status alone cannot tell you
when the stage started or ended. Use [Realtime](services.md#inspect-live-tasks)
to check whether a service is healthy now.

## Check for missing evidence

The tool reports these fields under `completeness`.

| Field | How to interpret it |
| --- | --- |
| `commit_resolved: false` | Git metadata was unavailable. Check the commit recorded on the deployment. |
| `journal_available: false` | Node Journal is disabled or a read failed. Earlier results can still be present. |
| `correlation_incomplete: true` | Some records could not be tied to one attempt. Examples include missing target lists and overlapping attempts for the same service. |
| `journal_truncated: true` | Reading stopped at the limit of 20 pages of 100 records or a repeated cursor. Unread pages may contain failures. |
| `omitted_events` | Number of distinct relevant events left out of the response after reading. Excludes duplicates and unread pages. |
| `truncated: true` | The response left out events or journal pagination stopped early. |

The timeline normally keeps up to 100 events. It retains the commit and
all observed error and critical events even if they exceed that number.
An empty timeline cannot rule out activity outside the retained history.
For a gap, check the affected service and time window directly in Node Journal.
