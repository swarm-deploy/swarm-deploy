# Diagnostics and incidents

[AI Assistant](../assistant.md)

Start with the symptom, the service or stack and the time it happened. Include an alert
or deployment ID if you have one. A short name such as `api` can match several stacks.
The assistant may ask you to select the target.

## A service is unhealthy

> Why is prod/api running two replicas when it should have three?

`service_health_get` checks the current service, tasks, node readiness, relevant alerts
and recent deployment history. A temporary deficit during startup may clear on its own.
Check the expected readiness time and look for task failures before restarting a service.

Use the failing task's logs to investigate a specific exit. Service logs combine output from
multiple tasks and can be truncated. Missing observations or an unavailable source leave
the diagnosis incomplete.

## An API request was slow or returned HTTP 500

> Which requests to the API took the longest in the last 15 minutes?

With [Trace Explorer](tools.md#reading-traces) enabled, include the service,
time range and route if known. The assistant can search without a trace ID.
If you have one, include it to identify the exact request. Compare server spans
within the observed sample. A server span covers only part of the client wait.

Check the HTTP response code in a span or request log. An OpenTelemetry error
can have another cause. Docker events can show a container restart, but they
cannot establish HTTP status or latency. If the service went offline, also
check task state and deployments near the outage.

## A deployment failed

> Did the init job fail, or did the rollout stall after it finished?

Start with `incident_context_get`. It connects the alert to deployment attempts, init job
diagnostics and the [deployment timeline](../deployment-timeline.md). A failure during
preparation can leave an alert without a deployment. For an older incident, include
resolved alerts in the search.

A successful deployment describes what the last attempt verified. An unchanged service
may have skipped a health check, and [externally managed replicas](../drift.md#replica-ownership-during-deployments)
can use specification-only verification. Check live health separately.

## Nodes disconnected and containers restarted

> Which tasks were replaced after the nodes reconnected?

1. Find each affected node alert. The assistant can inspect them together, even without
   a related deployment.
2. With Node Journal and `docker_event_list` access, the assistant samples events from one
   minute before detection through five minutes after recovery. For an open alert, the
   window ends five minutes after detection.
3. If the sample is truncated, follow up on the same nodes and time range. Compare exits
   with replacement starts. A nearby exit alone proves neither replacement nor causation.

## Telegram notifications fail

> Did Telegram recover, and did the failed notification reach its chat?

A `messenger_unavailable` alert for `telegram` describes swarm-deploy's
request to the Telegram API. Check the [messenger health alert](../notifications.md#messenger-health)
and ask the assistant to check `outbox_status_get` for delivery failures.
A response can resolve the alert even if Telegram rejected the message.
For `messenger_misconfigured`, check the named chat and its routing settings.
Verify receipt in the chat itself.

If a service such as `assistant-telegram-bot` failed at the same time,
check its tasks and logs separately before linking the incidents.

## Other checks

| Question | What to verify |
| --- | --- |
| Can I lower the memory limit? | Check peaks, OOM kills, replica skew and placement headroom in Node Journal. Missing samples do not imply zero usage. |
| Is the certificate valid? | TLS checks run from swarm-deploy. Check the hostname, trust chain and expiry separately from HTTP availability. |
| Is the Git remote reachable? | Repository diagnostics use the local checkout and the last observed remote result. They do not initiate a fetch. |
| Is the notification queue growing? | Compare [delivery metrics](../notifications.md#validation-and-runtime-errors) over time. One snapshot cannot establish a trend. |

## Save a postmortem

Once the incident is identified, ask the assistant to save a postmortem. Listing alerts alone
does not qualify a chat as an investigation. Inspect the incident first. The cause or impact
can remain unknown.

The assistant gathers evidence from the chat and uses known alert and deployment IDs to
refresh details when available. It then generates a structured report and checks references
against the evidence. If a lookup fails, the report may rely on the chat alone.

Look for the saved postmortem artifact in the conversation. To compare incidents later,
ask the assistant to search saved reports by symptom, stack or service.
