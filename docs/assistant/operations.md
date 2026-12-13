# Operations and confirmation

[AI Assistant](../assistant.md)

The model can propose a [supported change](tools.md#operations). The backend owns the pending
operation, validates its arguments and asks for explicit confirmation. A direct model call
to a tool marked `Writable` is rejected before execution.

## Confirm a change

For a known service, a restart takes two user messages.

```mermaid
sequenceDiagram
    participant U as User
    participant C as Chat
    participant M as Model
    participant O as Operations
    participant S as Swarm
    U->>C: Restart prod/api
    C->>M: Request with allowed schemas
    M-->>C: operation_prepare
    C->>O: Validate target and action
    O-->>C: Confirmation prompt
    C->>C: Save reply and activate pending operation
    C-->>U: Restart api in stack prod?
    U->>C: Yes
    C->>O: Handle pending confirmation
    O->>O: Claim operation and recheck access
    O->>S: Restart service
    S-->>O: Result
    O-->>C: Formatted reply
    C-->>U: Restart outcome
```

- **Prepare.** The model calls `operation_prepare` alone. The engine exposes it when
  at least one permitted operation is available in a writable chat.
- **Collect.** The backend asks for missing input, such as a replica count. If multiple services
  match, the response can include `selection` options. When a catalog lookup finds no match,
  the [service resolver](../../internal/modules/assistant/application/operations/target_resolver.go)
  can ask the model to select a candidate and checks the result against the catalog.
- **Confirm.** Reply `yes`, `confirm`, `да` or `подтверждаю` in the same chat.
  To cancel, use `no`, `cancel`, `нет`, `отмена` or `отменить`. An expired operation or
  a process restart requires a new request.
- **Execute.** The [operation handler](../../internal/modules/assistant/application/operations/flow.go)
  claims the pending operation once, checks the target where applicable and rechecks access.
  It formats the result or reports an error directly. A malformed result can fail the request.
  Confirmation does not start another model loop.

In a read-only chat, `operation_blocked` returns a [structured refusal](api.md#interpret-the-response)
without staging anything. A later “yes” cannot grant permission.

## Runtime actions and manual sync

A restart scales a service to zero and restores the previous replica count. Scaling changes
the desired replica count in Swarm. Neither action updates Compose in Git.
See [replica ownership](../drift.md#replica-ownership-during-deployments) for reconciliation behavior.

`deploy_sync_trigger` requests manual synchronization, equivalent to `POST /api/v1/sync`.
Check deployment history separately to verify the result.

## Pause Sync

Use `sync_pause_get` to check direct and effective pauses. A stack pause can overlap a service
pause. Resuming the stack leaves any direct service pauses in place.

Specify the timezone if the deadline is outside the [installation timezone](configuration.md#calendar-timezone).
The model supplies an absolute RFC3339 `expires_at` for a timed pause. Check the displayed
deadline, UTC offset and IANA zone before confirming. The backend passes the same instant
to GitOps. Omit the deadline for a pause without expiration.

A service pause can include a replica change. The backend applies the pause first.
If scaling fails, the pause remains active and retrying the replica change requires confirmation.

## Change self-heal for a service

Ask the assistant to enable or disable self-heal for a managed service. It checks the Compose service label
in the write base, then the stack policy, then the global policy. If the effective policy already matches the
request, the assistant reports its source and ends the operation. Otherwise it asks for confirmation to set
`org.swarm-deploy.service.sync.policy.selfHeal` under the service's Compose `deploy.labels` to the string
`"true"` or `"false"`. For a disable request, if self-heal is still enabled when the assistant rechecks the
write base but its source has changed, the assistant asks for confirmation again with the updated source.

A confirmed change is published on a proposal branch. The policy takes effect when the change reaches the
tracked branch and GitOps syncs it. Disabling self-heal affects automatic drift repair for the selected
service. Drift detection, normal deployments, Pause Sync, and replica management continue as configured.
If `assistant.tools` is set, allow each action by its own tool name.

## Pin the running service image in Git

Ask the assistant to pin the image currently running for a managed service. It reads
`services.<service>.image` from the write-base Compose file and calls `ServiceManager.ListTasks` for the exact
stack/service selected through the normal service resolver. Only tasks whose current state is `running` are
evidence. Completed historical tasks are ignored, while both old and new running tasks during a rollout are
included. The operation never resolves a tag through a registry.

Every running task must expose a valid `sha256` digest in its task image reference. All running digests must be
equal, and the normalized repository and tag must match the Compose value. The confirmation shows the exact
service, running-task count, current Git image, and proposed image. The edit preserves the Compose image spelling
and appends `@sha256:...` through `shared/yamledit`. No other Compose field is changed.

The assistant does not ask for confirmation when Git already contains the same pin, running tasks are absent,
a digest is missing, a rollout has multiple running digests, or Git contains another repository, tag, or digest.
Before publishing it rereads both Compose and running tasks for the previously selected service. Changed evidence
invalidates the confirmation and is evaluated again. A confirmed change uses the same proposal branch, push, and
GitHub pull-request integration as self-heal proposals. Add `service_image_pin` to `assistant.tools` when an
explicit allowlist is configured. Docker access in this workflow is read-only.

## Git proposal credentials

The writer uses `gitops.git.repository` and `gitops.git.branch` by default. Set `gitops.git.push.repository`,
`gitops.git.push.branch`, or `gitops.git.push.auth` to override those settings. Write auth inherits sync
credentials only when using the sync repository. For GitHub, set `gitops.git.push.apiTokenPath` to a mounted
token file with permission to open pull requests in the write repository. The assistant returns the branch
and, when available, the pull request link.

For a fine-grained GitHub personal access token, select the write repository and grant read access to
**Contents** and read and write access to **Pull requests**.

GitHub grants read access to repository metadata automatically. The token under `apiTokenPath` is used only
for the GitHub API. Git authentication under `gitops.git.push.auth` is configured separately. A branch can
therefore be pushed successfully even when the API token cannot create a pull request. In particular, a token
without **Contents: Read-only** can cause GitHub to return `422 Validation Failed: not all refs are readable`.
Editing the permissions of an existing token does not change its value, so the mounted secret does not need to
be replaced unless the token is regenerated.
