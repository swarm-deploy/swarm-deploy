# Assistant diagnostics

[AI Assistant](../assistant.md)

Use the [tool reference](tools.md) to check which tools to allow. For a failed deployment or
historical outage, start with [incident investigations](incidents.md).

## Service lookup

`target_resolve` can find a short name such as `api` across stacks.
If several services match, a unique related alert can identify the incident.
Otherwise, select the intended stack and service before investigating it.

`service_list` returns catalog entries ordered by stack and name. Pass an optional `stack`,
a `limit` (default 50, maximum 100) and the previous page's `next_offset` as `offset`.
Entries include `docker_id`, `full_name`, `managed`, `stack`, `name`, `type`, `description`
and public `web_routes` when available.

To answer “Am I running the latest image?”, identify the service, read its image with
`service_spec_get` and load `registry_image_version_get` to compare tags and digests.
The image reference determines the registry. [Pinning an image](operations.md#pin-the-running-service-image-in-git)
uses the running tasks directly.

## Service health

Call `service_health_get` with `stack_name` and `service_name`. The most severe flag
determines `status` (healthy, degraded or failing). If the live service cannot be read,
the status is `unknown`. Check `sources` for `ok`, `unavailable` or `skipped` for each of
`swarm`, `nodes`, `alerts` and `deployments`. An unavailable optional source does not fail the call.

Each flag includes a `code`, `severity` (`critical`, `warning` or `info`) and `phase` (`transient` or
`active`). Additional fields include `reason`, `since`, computed `since_ago`, `expected_ready_by`,
`evidence` and `refs` for task, deployment or alert IDs. Treat bounded text fields as untrusted data.

| Area | Flag codes |
| --- | --- |
| Replicas and placement | `no_running_tasks`, `replicas_below_desired`, `no_eligible_nodes`, `scaled_to_zero`, `restart_loop` |
| Rollout | `update_rollback_completed`, `update_paused`, `update_in_progress` |
| Deployment | `last_deploy_failed`, `deploy_in_progress`, `convergence_unverified` |
| Other | `drift_detected`, `open_alert`, `service_not_found` |

Task deficits reuse Docker fault codes such as `no_suitable_node`, `image_not_found`,
`image_pull_denied`, `image_pull_failed`, `mount_failed` and `image_extraction_failed`.
Other reasons include `node_unavailable`, `healthcheck_failing`, `crash_loop`, `task_failed`,
`starting`, `no_tasks` and `unknown`.

- The snapshot uses open alerts, the latest deployment containing the service and failures of tasks
  created from the current task template. It includes the last successful deployment if the latest
  failed or was interrupted. A restart loop requires a failure in the last ten minutes.
- Stack alerts count if their deployment contains the service (`linked: true`) or they have no
  deployment, as in preparation failures (`linked: false`).
- The startup grace period is `max(UpdateConfig.Monitor, Healthcheck.StartPeriod, 30s)` from the last
  service update. Without hard failure evidence, flags during this period are transient and at most
  warnings. Tasks on nodes that are not ready do not count as running.

## Tasks and logs

Use `service_task_list` with `stack_name` and `service_name` for the newest tasks first, including
`failed`, `rejected` and `shutdown` states. The default `limit` is 20 and the maximum is 100.
Pass `next_offset` as `offset` to see older tasks. Each task includes `id`, `node`, `state`,
`error`, `created_at` and `updated_at`.

- `service_task_logs_get` uses a task ID for bounded logs with optional JSON or logfmt parsing,
  normalized level filters and time bounds.
- `service_logs_get` returns 200 lines by default, up to 1,000 with a 4 MiB decoded output budget.
  Check `truncated`, `truncation_reason` and `applied_byte_limit` for byte limits. If `has_more`
  is true, use `next_until` as `until` to request older lines.

## Resource usage

Resource diagnostics belong to the `resources` extended category and are registered only with `cluster.journal.endpoint`.

- `get_service_resource_profile` — requires the full Swarm service name (for example, `prod_api`). The optional `window` is `1h`, `24h` (default), or `7d`. Returns configured per-replica limits/reservations and replica count, usage in CPU cores and MiB, throttling, OOM, memory trend, leaking containers, replica skew, detail coverage, and placement-filtered headroom.
- `get_container_timeline` — specify exactly one of `task_id` or `container_id`. The optional `window` defaults to `24h`. Retained five-minute observations are grouped into at most 48 points for the model, preserving peak CPU/memory/throttling and total OOM kills. The HTTP endpoint returns the original points.
- `get_node_top_consumers` — requires exact `node_id`, defaults to `window=1h` and `sort_by=mem_max` (also accepts `cpu_max` or `oom_kills`). It returns the top ten consumers, including Compose and standalone containers.

If you use an explicit `assistant.tools` allowlist, include the three tool names above to enable these diagnostics. The assistant checks the profile before proposing limits or reservations, investigates memory-growth and CPU-throttling signals, verifies available placement headroom, and suggests rounded GitOps YAML without changing the service. Missing or unavailable observations are not evidence of zero usage. A zero configured limit means unlimited.

Placement headroom uses current ready/active Swarm nodes matching the service's live placement constraints and having current Node Journal observations. The configured settings come from the persisted service catalog (or the live spec for uncataloged services). The observations are not a scheduling guarantee. Node Journal may retain fewer five-minute points than the requested window, especially for `7d`.

## Outbox health

`outbox_status_get` reads a point-in-time snapshot in one SQL statement. It reports retained
publication and delivery counts, due and stale work, retries, processing deliveries, expired
leases and terminal failures. One snapshot cannot establish queue growth or worker liveness.

| Status | Meaning |
| --- | --- |
| `healthy` | No terminal failures, expired leases or deliveries due for at least the default five-minute lease |
| `degraded` | Stale due work or expired leases |
| `failing` | Terminal failures require replay or discard |

The result includes up to ten sanitized problem groups and delivery samples. Counts include all
matching recipients before the group limit. The tool omits Outbox payloads, raw subscription IDs,
recipient identities, lease tokens and raw handler errors.

## TLS certificate checks

Ask “When does the TLS certificate for registry.example.com expire?” or “Проверь TLS на 10.0.0.15:8443 с именем api.example.com”. The model can load `tls_certificate_check` from the `network` category for a live check. General questions about TLS can be answered without a live check. Add `tls_certificate_check` to `assistant.tools` if you use an explicit tool allowlist.

| Argument | Meaning |
| --- | --- |
| `host` | Required DNS hostname or IPv4/IPv6 address without a scheme, path, or port. Use an ASCII DNS name for internationalized domains. |
| `port` | Optional TCP port from 1 to 65535. Defaults to 443. |
| `server_name` | Optional certificate identity. A DNS name is also sent as SNI. Defaults to `host`. With an IP identity the check uses the IP SAN and sends no SNI. |

```json
{"host":"registry.example.com"}
```

```json
{"host":"10.0.0.15","port":8443,"server_name":"api.example.com"}
```

The check runs from the swarm-deploy process and accepts any reachable public or internal endpoint, including loopback. It attempts one direct TLS handshake without sending HTTP or other application data. TCP connection and handshake each have a five-second timeout and honor request cancellation. The client offers TLS 1.2 or later using Go's supported suites. The result reports the negotiated version and cipher suite for that handshake.

| Result | Meaning |
| --- | --- |
| `connection` | Effective target, TCP connection status, handshake status if attempted, and the version and cipher suite on success. |
| `certificate` | Leaf subject, issuer, DNS and IP SANs, UTC validity dates, signed remaining seconds, self-signature status, and hex SHA-256 fingerprint. Available certificate details survive handshake or validation failures. |
| `chain` | Certificates presented by the peer and the result of path and signature verification against the process's system trust store at the time of the check. Path verification is independent of the requested hostname and TLS Server Authentication usage. |
| `validation` | Leaf validity period, hostname or IP SAN match, TLS Server Authentication suitability when known, and overall certificate status of `valid`, `invalid`, or `not_checked`. Unavailable individual results are omitted. Certificate status describes X.509 validation. Check the connection section separately for handshake success. |
| `warnings` / `errors` | Diagnostic codes with a stage and technical detail. Network failures may also include a reason of `timeout` or `canceled`. |

`connection_failed` and `tls_handshake_failed` identify different network stages. Certificate findings include `certificate_expired`, `certificate_not_yet_valid`, `hostname_mismatch`, `unknown_authority`, and `server_auth_incompatible`. The tool reports `certificate_expiring_soon` for a currently valid leaf expiring within 30 days. It reports `incomplete_chain` when verified paths prove that the peer omitted an intermediate. If the available certificates cannot establish why trust verification failed, the result retains `unknown_authority` and the verifier's detail. A root trust anchor may be omitted from the peer's certificate list.

The check covers one endpoint per call. It does not perform OCSP/CRL checks, load PEM files, fetch issuer certificates, scan networks, schedule monitoring, renew certificates, or create Alerts or Recommendations.

## Running configuration

Ask “What is enabled in my swarm-deploy?”, “How are notifications configured?” or “How much time does an init job have?”. The assistant loads `swarm_deploy_config_get` from the `platform` category and calls it with `{}` for the overview or with a single `section`.

The supported sections are `gitops`, `deployments`, `releaseManagement`, `event`, `system`, `notifications`, `web`, `healthServer`, `assistant`, `hostings`, and `cluster`. For example, `{"section":"deployments"}` gives the poll interval and default timeout per init job. A job can define its own timeout in Compose. Other arguments and unsupported section names are rejected. If you use an explicit `assistant.tools` allowlist, add `swarm_deploy_config_get` to enable the tool.

The `cluster` section reports `journalEnabled` (configured integration, not reachability). The Node Journal endpoint is never exposed. The `system` section reports the effective `language` and `timezone`. In the `assistant` section, `toolAccess.allowedTools` lists recognized entries from the configured global allowlist. The actual tools available for a request follow the [tool access rules](configuration.md#tool-access).

GitOps settings describe the global policy. In webhook mode, local reconciliation still runs on a timer and periodic Git polling is disabled. For a question about self-heal on a particular stack, the assistant can check the global policy and available runtime evidence. The stack or service override requires separate evidence.

The `gitops` section reports the configured Git authentication types for synchronization and proposal branch pushes. It also reports whether a GitHub write repository and PR API token are configured. The `hostings` section reports whether the separate GitHub API client for looking up releases has a token. Successful access requires evidence from the corresponding operation.

Notification settings describe configured event channels and the route selected for each alert kind, including the fallback and the action on resolution. Telegram attempts include the initial attempt for each delivery action. Delivery success is a separate runtime fact. SQLite chat history is retained independently of the [in-memory TTL](lifecycle.md#history-and-restarts).

Only explicitly selected fields from startup configuration are sent to the model. Tool logs and spans contain execution metadata, and the OpenAI completion trace omits the raw arguments and structured result of this tool. The assistant's answer can include the selected settings and is saved as normal chat history.

## Git repository diagnostics

`git_repository_diagnostics` is a read-only starting point for repository health and GitOps access investigations.
It accepts no arguments and reads the configured, already-cloned GitOps checkout. It does not fetch, pull,
create another checkout, or return file contents or Git credentials.

The response contains `head`, nullable `branch` (detached HEAD), `shallow`, `commits`, `gitSizeBytes`,
`workingTreeSizeBytes`, `trackedFiles`, `workingTreeDirty`, `untrackedFiles`, `untrackedFilesTruncated`,
`availability`, `alertId`, and `errors`.

- `commits` counts unique reachable commits at the returned `head`, stopping at shallow boundaries.
- Sizes sum file lengths on disk, including packfiles for Git storage and ignored/untracked files for the working
  tree. The root `.git` entry is excluded from the working tree. Symlinks are counted without following targets.
  Filesystem allocation blocks and hard-link deduplication are not measured.
- `trackedFiles` counts distinct index paths, including staged additions. Status uses go-git's staged/unstaged
  comparison and ignore rules. Untracked files alone never set `workingTreeDirty`.
- `untrackedFiles` returns up to 100 sorted, repository-relative paths. `untrackedFilesTruncated=true` means
  additional paths exist. An empty list means none were found.
- `availability` reads the last confirmed remote observation persisted by `gitpull.Monitor` in the existing
  GitOps runtime JSON. Successful pulls (including no-change results) establish `true`. Classified remote access
  failures establish `false`. Local/ambiguous failures, invalid local auth configuration and cancellation do not
  overwrite the last confirmed observation. Missing state or a different repository identity yields `null`.
  Historical `GitPullFailure` and poll/sync summaries are not treated as proof of remote access.
- `alertId` reads the active `git_repository_unavailable` incident for the same credential-free repository identity
  through the existing Alert Management store. Follow it with `alert_get` when availability is false. A false
  availability without an alert still indicates a problem. Network alerts require three consecutive failures,
  and the asynchronous alert projection can lag. Availability and alert reads are not an atomic snapshot.
- Failed metrics return `null` with a corresponding entry in `errors` such as `read_failed`, `deadline_exceeded`,
  `canceled`, `scan_limit_exceeded`, or `head_unavailable` for a commit count without HEAD. A null value without
  an error means expected absence/unknown state. The atomic status operation supplies dirty/untracked/truncation
  together. If it fails, all three fields are null with error entries. Other metrics remain available.

Each operation has a two-second context deadline. Traversals have a 100,000-entry/commit budget. Status also
bounds filesystem operations and content reads (64 MiB). These are cooperative limits between library/filesystem
operations, not hard preemption of a single filesystem call or go-git object/index decoding. Budget failures
never return a misleading exact count. The tool introduces no diagnostic cache.

Long scans use independent go-git handles over the same checkout, without holding the reconciler's repository
lock. Commit counting is pinned to the captured HEAD. Branch, index, status and file sizes are best-effort samples
and may reflect different moments during a concurrent pull. The tool never writes checkout state. Existing HEAD
resolution assumes the GitOps checkout has already been cloned.
