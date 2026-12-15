# Operations and confirmation

[AI Assistant](../assistant.md)

The model can propose a [supported change](tools.md#operations). Only the backend can
execute it, after validating the target and receiving explicit confirmation.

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

If the target is ambiguous or an argument is missing, the assistant asks for clarification
first. Review the exact service and proposed change before replying `yes` or `да` in the
same chat. Use `no` or `нет` to cancel.

Confirmation becomes active only after the prompt is saved. The backend rechecks access,
executes the action and reports the outcome without another model round. If the operation
expires or the process restarts, request the change again.

## Read-only chats

Set `read_only: true` when creating a chat. This choice persists for the conversation.
A request to change Swarm or GitOps state returns a refusal without a pending operation.
A later “yes” cannot override that restriction.

## Runtime actions and manual sync

A restart scales a service to zero before restoring its previous replica count. Expect
an interruption. Restarting or scaling a service leaves Compose in Git unchanged.
Check [replica ownership](../drift.md#replica-ownership-during-deployments) to understand
what the next reconciliation may change.

A manual sync starts reconciliation. Check the deployment history to verify its outcome.

## Cron jobs

Requires Cron Controller (`cron.endpoint`). The assistant resolves the target against discovered
Cron jobs (`job_id`, `stack/service`, or service name), verifies that the Swarm service exists,
its schedule specification is valid, and no blocking run holds the execution slot, then shows the
job target, schedule, and timezone for confirmation. Manual launches do not shift the scheduled
next run. For an accepted or blocked launch, **Run history** opens the service's run history
over the chat. The accepted or blocking run expands if it is on the current page. Closing the
drawer returns to the same reply. Markdown exports include the history link and the run ID
when available. Set `web.origin` to enable the Telegram button. The public link includes
`web.basePath`.

## Pause Sync

Review the scope and deadline before confirming. The assistant shows the deadline in the
installation timezone with its UTC offset. Omitting the deadline leaves the pause active
until resumed. Resuming a stack leaves direct service pauses in place.

If you also request a replica change, the assistant pauses the service first. If scaling
fails, the pause remains active. Retrying the replica change requires confirmation.

## Git proposals

Self-heal changes and image pins create a proposal branch and, when available, a pull request.
The change takes effect after it reaches the tracked branch and GitOps syncs it.

- **Self-heal.** The assistant checks the [effective policy](../drift.md#self-heal-policy)
  before proposing a service override. If the policy already matches, it reports the source
  and skips the edit. Disabling self-heal leaves drift detection and normal deployments active.
- **Image pinning.** The assistant uses the digest from running tasks. All running tasks
  must agree on one digest and match the repository and tag in Git. A mixed rollout or
  missing digest prevents pinning. The assistant rechecks the plan before publication.

### Write access

The writer defaults to the sync repository and branch. Override them with
`gitops.git.push.repository` and `gitops.git.push.branch`. Configure `gitops.git.push.auth`
for a different repository. Sync credentials are inherited only for the same repository.

For GitHub pull requests, mount a separate token at `gitops.git.push.apiTokenPath` with
**Contents** read access and **Pull requests** read and write access on the destination
repository. A branch push can succeed even when pull request creation fails.
