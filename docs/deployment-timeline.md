# Deployment timeline

Ask the [assistant](assistant/diagnostics.md#a-deployment-failed) to
reconstruct a rollout, for example **“For the last prod/api deployment,
did the migration finish before the first task failed?”**

Allow `deploy_timeline_get` in the [tool settings](assistant/configuration.md#tool-access).
Give the assistant the deployment ID or allow `deployment_list` so it can
find the ID. Set `cluster.journal.endpoint` to include Docker events from
Node Journal. Without it, the assistant can still use recorded attempts,
Init Jobs and available Git metadata.

## Read the sequence

- The timeline uses the Git author's timestamp. It can predate the
  controller's first observation of that commit.
- Compare attempt numbers to distinguish the initial rollout from a retry.
  Check which services each attempt targeted and which it skipped.
- Init Job and attempt results use their recorded finish times.
- Service updates, task failures and container exits come from Node Journal.
  A match requires the same stack, a targeted service and a timestamp
  inside the attempt. A manual update can also match these conditions.

Events appear in source-time order. A stage status alone cannot tell you
when the stage started or ended. Use [Realtime](services.md#inspect-live-tasks)
to check whether a service is healthy now.

The timeline can include the commit author's name, email and message.
It excludes Git diffs, Compose files, environment values, raw Docker
attributes and unfiltered Init Job output. Failure diagnostics can include
a masked excerpt. Open [job logs](init-deploy-jobs.md#inspect-a-failure)
separately for the original output.

## Check for missing evidence

If Git metadata is missing, look up the commit recorded on the deployment.
If Node Journal is unavailable or a read stops early, the timeline can
omit Docker events, including failures. It also excludes events that
could match two overlapping attempts and skips Docker events for older
attempts with no recorded targets.

Long timelines keep the errors the assistant retrieved but can omit
routine events. **A gap does not rule out Docker activity.** Check the
affected service directly in Node Journal, narrowing the time range to
the attempt.
