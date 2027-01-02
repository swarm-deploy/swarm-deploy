# Notifications

Configure the bot token, proxy and named chats under
`notifications.messengers.telegram`. Telegram requires a `default` chat.
Once configured, it sends [alert notifications](#alert-lifecycle)
automatically. To receive events such as `DeploySuccess`, add a rule
under `notifications.events`. See the [example](#example).

- Set `chats` to a name or list of names. Omitting it selects `default`.
  Unknown names, duplicates and empty destinations fail validation.
- Set `message` to a Go template or omit it to use the standard message.
- When upgrading, replace `notifications.on` with `notifications.events`.
  The old key prevents startup. Remove `notifications.events.SendNotificationFailed`
  if present. This retired route triggers a startup warning.

## Notification actions

When `web.origin` is configured, swarm-deploy adds localized actions to notifications
that have a web destination. `DeploySuccess` opens its deployment, and every alert
opening or resolution opens the alert. The URL combines `web.origin`, `web.basePath`,
and the application route. Without `web.origin`, notifications do not include actions.

Action labels follow `system.language`. Telegram renders actions as one inline button
per row. Custom webhooks receive an `actions` array alongside `Payload`.
Notification routes do not accept a `buttons` field.

## Alert lifecycle

Notification configuration uses the exact PascalCase alert names `SyncFailed`,
`NodeDisconnected`, `GitRepositoryUnavailable`, `ServiceDrift`,
`MessengerUnavailable`, and `MessengerMisconfigured`.
Each named rule replaces `notifications.alerts.default` for that kind.
With no matching rule and no fallback, Telegram sends the built-in opening
and resolution messages to the `default` chat. Alerts remain available in
the UI even without Telegram.

An alert sends one new message when opened. Repeated detections update its alert record
without sending another message. On resolution, `reply` (default) sends a reply
and `edit` updates the original message. A new opening after resolution has a
new alert ID and a new initial message.

For `NodeDisconnected`, the default opening message includes the hostname
(or node ID) and the [Swarm status message](event-history.md) when available,
for example `worker-1: heartbeat failure`. Otherwise it shows
`Swarm node is not ready`. Include `{{ .Message }}` in a custom alert template
to display the same detail.

Alert history retains every open alert and the 100 most recently resolved alerts across
all kinds and resources. The standard Git resolution message reports when a repository
was removed from configuration. When access returns, it reports recovery.

Resolution uses the original chat and topic even if you rename or remove
the alias. Losing access to the original destination can prevent
delivery. Check the [delivery diagnostics](#validation-and-runtime-errors).

Alert templates expose `ID`, `Kind`, `Title`, `Message`, `ResourceType`, `ResourceID`, `OpenedAt`,
`DeploymentID`, `ResolvedAt`, `Resolution` and `ResolutionReason`.
Use `{{ .ResourceID }}` to identify the affected resource.
`DeploymentID` is populated for synchronization failures after a deployment
attempt starts. A notification can link directly to its UI modal with
`/deployments?deployment_id={{ .DeploymentID }}`. Preparation failures may leave it empty.
Custom opened and resolved templates are validated when configuration loads, with the
exact path such as `notifications.alerts["SyncFailed"].telegram[0].resolved.message`
in an error.

Open **Events & Alerts** and select **Alerts** to see openings and resolutions. They have no
[Event History](event-history.md) entries. Delivery is independent for
each recipient. Temporary Telegram errors are retried. If the original
message is missing or can no longer be used, a resolution can arrive as
a separate message. A crash after Telegram accepts a message but before
swarm-deploy records the result can cause a duplicate.

## Messenger health

Check [delivery](#validation-and-runtime-errors) separately from recovery.
A Telegram API response can resolve an availability alert even when the
message was rejected.

| Alert and resource ID | Opens when | Resolves when |
| --- | --- | --- |
| `messenger_unavailable` on `telegram` | A notification request fails in transit or receives HTTP 5xx. | Telegram returns a non-5xx response. |
| `messenger_misconfigured` on `telegram:<chat-name>` | Telegram rejects the configuration for a named chat. | A delivery to the same named chat succeeds. |

Availability alerts stay out of Telegram. A configuration alert skips the
failing chat but can reach other configured destinations. Delivering these
alerts cannot trigger further messenger alerts. Deliveries to a previously
saved chat that is no longer configured only affect availability.

## Template API

Use the fields for the selected event directly at the template root.
This example formats a `DeploySuccess` message.

```gotemplate
{{ .Status }}
{{ .StackName }}
{{ range .Services }}{{ .Name }}: {{ .Image }}{{ end }}
{{ range .Releases }}{{ .ServiceName }} by {{ .Author }}: {{ .Body }}{{ end }}
```

Each event exposes the fields listed in its row. `OccurredAt` is in UTC.

| Event types | Payload fields |
| --- | --- |
| `DeploySuccess` | `ID`, `DeploymentID`, `AttemptID`, `Type`, `Status`, `StackName`, `Services` (`Name`, `Image`), `Releases` (`ServiceName`, `Author`, `Body`), `Commit`, `OccurredAt` |
| `NodeLabelsChangeRequested` | `ID`, `Type`, `NodeID`, `Action`, `Key`, `Value`, `Username`, `Message`, `OccurredAt` |
| `NodeJoined`, `NodeConnected`, `NodeDisconnected` | `ID`, `Type`, `NodeID`, `NodeName`, `Role`, `Status`, `Message`, `OccurredAt` |
| `ServiceMissed`, `ServiceDrifted`, `ServiceDriftFixed`, `ServicePruned`, `ServiceReplicasIncreased`, `ServiceReplicasDecreased`, `ServiceRestarted` | `ID`, `Type`, `StackName`, `ServiceName`, `Commit`, `Reason`, `Username`, `PreviousReplicas`, `CurrentReplicas`, `Message`, `OccurredAt` |
| `StackOrphaned` | `ID`, `Type`, `StackName`, `Revision`, `Message`, `OccurredAt` |
| `ServiceCatalogUpdated` (empty `StackName` means full catalog), `SyncManualStarted`, `WebhookReceived`, `NetworkCreated` | `ID`, `Type`, `StackName`, `Username`, `Queued`, `NetworkName`, `NetworkID`, `Driver`, `Message`, `OccurredAt` |
| `SecretCreated` | `ID`, `Type`, `SecretID`, `SecretName`, `Username`, `Message`, `OccurredAt` |
| `UserAuthenticated` | `ID`, `Type`, `Username`, `Message`, `OccurredAt` |
| `AssistantPromptInjectionDetected` | `ID`, `Type`, `Detector`, `Username`, `Message`, `OccurredAt` |

To receive node label change requests, configure
`notifications.events.NodeLabelsChangeRequested`. In custom templates, check
`{{ if eq .Action "set" }}` before using `.Value`. The webhook payload omits
`value` for `remove` and `username` when the actor is unknown. See
[Event History](event-history.md) for when the request is recorded.

Configure `notifications.events.SecretCreated` for standalone Docker secrets
created through swarm-deploy. To include the creator when known, use
`{{ .SecretName }}{{ if .Username }} by {{ .Username }}{{ end }}`.
The webhook omits `username` when the creator is unknown.

Shared template fields map to these JSON and Event History names.

| Template field | JSON and Event History attribute |
| --- | --- |
| `.StackName` | `stack_name` |
| `.ServiceName` | `service_name` |
| `.DeploymentID` | `deployment_id` |
| `.AttemptID` | `attempt_id` |
| `.Commit` | `commit` |
| `.Reason` | `reason` |
| `.Username` | `username` |
| `.NodeID`, `.NodeName` | `node_id`, `node_name` |
| `.NetworkID`, `.NetworkName` | `network_id`, `network_name` |
| `.SecretID`, `.SecretName` | `secret_id`, `secret_name` |
| `.Status` | `status` |

The former `.TriggeredBy` template field and `triggered_by` JSON field have been
removed. Use `.Username` in manual sync templates. The obsolete
`stack` and `service` aliases are not available in notification JSON.

`DeploySuccess.Services` lists only the services selected for that attempt.
An attempt without selected services, such as one that only prunes removed
services, sends no `DeploySuccess` notification. `ServicePruned` reports
each removal.

With [Release Management](release-management.md) enabled, `.Releases`
contains excerpts for targeted services with release metadata. The
release body is text, so any template expressions inside it stay literal.
swarm-deploy truncates plain-text Telegram messages at 4,096 UTF-16 code units.
The webhook keeps the structured payload.

Use [`SyncFailed` alerts](#alert-lifecycle) for deployment failures,
preparation failures and interruptions. `notifications.events` rejects
`DeployFailed`, `DeployPreparationFailed` and `DeployInterrupted`.
A later reconciliation step can still open an
alert after a successful deployment. Inspect [the latest attempt](reconciler.md#diagnose-a-failed-sync)
for the failed stage and diagnostic.

## Date formatting

Use `date` with a Go time layout and a timestamp.

```gotemplate
{{ date "2006-01-02 15:04" .OccurredAt }}
```

The output uses UTC regardless of the server time zone. An absent timestamp,
such as `ResolvedAt` on an open alert, renders as an empty string.

## Validation and runtime errors

Restart swarm-deploy to apply changes to notification settings. At
startup each template is checked against a sample payload. An unknown
field, invalid function or syntax error can prevent startup. The error
identifies the YAML path. Check the field against the payload for that
specific event. For example, `DeploySuccess` exposes `{{ .StackName }}`.
Using `{{ .Stack }}` in its place prevents startup.

A template branch that the sample skipped can still fail during delivery.
Other destinations can succeed independently.

For a missing notification, check the configured route and the destination
chat. The [assistant tool](assistant/tools.md#extended-tools) `outbox_status_get`
reports current retries, failures and a sample of errors. It cannot confirm
that a particular message arrived. To track the queue over time, monitor
`swarm_deploy_outbox_deliveries` by `status` and `subscription_id`.

## Example

This runtime configuration fragment routes deployment messages to a named
chat. Replace the example origin, token path, chat IDs and topic IDs.

```yaml
web:
  origin: https://swarm-deploy.example
  basePath: /

notifications:
  messengers:
    telegram:
      botTokenPath: /run/secrets/telegram_bot_token
      retries: 3
      chats:
        default:
          id: "-1001234567890"
          threadId: 42
        deployments:
          id: "-1001234567890"
          threadId: 155
  events:
    DeploySuccess:
      telegram:
        - chats: deployments
          message: |
            💚 deploy {{ .Status }}
            stack: {{ .StackName }}
            at: {{ date "2006-01-02 15:04" .OccurredAt }} UTC
    NodeJoined:
      telegram:
        - chats: [default, deployments]
          message: "node joined: {{ .NodeName }}"
  alerts:
    default:
      telegram:
        - opened:
            message: "🚨 {{ .Title }}: {{ .Message }}"
          resolved:
            action: reply
            message: "✅ {{ .Title }}: {{ .Resolution }}"
    SyncFailed:
      telegram:
        - chats: deployments
          opened:
            message: "🔴 Synchronization failed: {{ .ResourceID }}"
          resolved:
            action: edit
            message: "✅ Synchronization recovered: {{ .ResourceID }}"
```
