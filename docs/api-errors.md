# Handling HTTP API errors

Check the HTTP status first. For a failed request, use `error_code` to decide what
to do and show `error_message` to the operator. The message can change with the
server version or language. If a code is unfamiliar, fall back to the HTTP status.

For example, a service restart can return HTTP 409 with this body.

```json
{
  "error_code": "service_restart_restore_failed",
  "error_message": "failed to restore replicas after scaling to zero, check the service replica count"
}
```

The service may still have zero replicas. Read its current state and confirm the
desired replica count before restoring it. Repeating the restart can fail because
the service now has zero replicas.

## Choosing the next action

| HTTP status | Error code | Action |
| --- | --- | --- |
| 400 | `invalid_argument`, `invalid_time_range` | Correct the request parameters or body. |
| 400 | `invalid_cursor` | Start a new listing without the cursor. |
| 400 | `service_mode_unsupported` | Check whether the service mode supports this operation. |
| 400 | `invalid_pause_expiration` | Choose a future expiration or request an indefinite pause. |
| 401, 403 | `unauthorized`, `forbidden` | Check authentication and access to the requested operation. |
| 404 | `not_found`, `stack_not_found`, `service_not_found`, `node_not_found`, `task_not_found`, `network_not_found`, `secret_not_found` | Verify the endpoint and refresh the resource list. |
| 404 | `stack_not_managed`, `service_not_managed` | Verify that GitOps manages the target before changing sync settings. |
| 404 | `deployment_not_found`, `deployment_logs_unavailable` | Check the deployment, attempt and job identifiers. A known job can lack collected logs. |
| 404 | `node_journal_disabled`, `journal_event_not_found`, `resource_profile_not_found`, `volume_not_found` | Check the integration, observation history and selected node. |
| 405 | `method_not_allowed` | Check the Allow header. |
| 409 | `service_update_conflict`, `node_update_conflict` | Read the latest state before deciding whether to repeat the update. |
| 409 | `service_zero_replicas` | Check the desired replica count before restarting. |
| 409, 500 | `service_restart_restore_failed` | Check live replicas as described above. |
| 400 | `invalid_secret_name` | Start the Docker secret name with a letter or digit. Use only letters, digits, dots, dashes and underscores. |
| 404 | `secret_manager_not_found` | Refresh the available secret managers. |
| 409 | `network_ambiguous` | Use a unique network ID. |
| 409 | `secret_manager_not_controllable`, `secret_manager_conflict` | Check the manager capabilities and existing operations. |
| 409 | `secret_already_exists` | Check the existing secret before creating another one. |
| 413, 415 | `request_too_large`, `unsupported_media_type` | Reduce the request size or correct the Content-Type header. |
| 500 | `internal_error` | Check server logs and verify the outcome of any mutation. |
| 502 | `secret_manager_error` | Verify whether the provider created the secret before trying again. |
| 503 | `node_journal_disabled` | Configure Node Journal before requesting storage observations. |
| 502, 503 | `node_journal_unavailable` | Check Node Journal connectivity and availability. |
| 503, 504 | `docker_unavailable`, `secret_manager_unavailable`, `secret_manager_timeout` | Check the dependency and verify the outcome before repeating a mutation. |

When creating a Docker secret, an empty value or a name outside the 1–64 character
limit returns `invalid_argument`. A name of valid length with invalid characters
returns `invalid_secret_name`.

Assistant requests retain their specific codes, including `invalid_context`,
`duplicate_context`, `chat_not_found`, `chat_busy`, `request_not_cancellable`,
`incident_investigation_required`, `postmortem_not_found` and
`assistant_storage_unavailable`. Cron operations can also return `reason` and
`blocking_run_id`. Use the latter to inspect a run that blocks another request.

## Successful requests and streams

A successful read can describe a failed deployment or assistant operation.
Inspect its status in the returned resource. An accepted sync request reports
whether it was queued. It does not confirm deployment success.

A log stream or file download can return a JSON error before data starts.
After the HTTP success response begins, an interruption ends the stream.
For task logs, check for the final `eof` event to distinguish normal completion
from an interrupted connection.

See the [OpenAPI contract](../api/api-server.yaml) for individual operations.
